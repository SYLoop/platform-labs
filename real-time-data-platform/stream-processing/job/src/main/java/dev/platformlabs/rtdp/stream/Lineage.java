package dev.platformlabs.rtdp.stream;

import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.time.Duration;
import java.time.Instant;
import java.util.List;
import java.util.stream.Collectors;
import org.slf4j.Logger;
import org.slf4j.LoggerFactory;

/** Posts OpenLineage run events for the Flink job to Marquez (same naming as dataplatform/lineage.py). */
public final class Lineage {
    private static final Logger LOG = LoggerFactory.getLogger(Lineage.class);
    private static final String PRODUCER =
            "https://github.com/yansigit/platform-labs/tree/main/real-time-data-platform/stream-processing";

    private Lineage() {}

    public static void emit(String url, String eventType, String namespace, String job, String runId,
                            String bootstrap, List<String> inputs, String output, String jobId, int parallelism) {
        if (url == null || url.isBlank()) {
            return;
        }
        String kafkaNs = "kafka://" + bootstrap;
        String ins = inputs.stream().map(t -> "{\"namespace\":\"" + kafkaNs + "\",\"name\":\"" + t + "\"}")
                .collect(Collectors.joining(","));
        String body = "{\"eventType\":\"" + eventType + "\",\"eventTime\":\"" + Instant.now() + "\","
                + "\"producer\":\"" + PRODUCER + "\","
                + "\"schemaURL\":\"https://openlineage.io/spec/2-0-2/OpenLineage.json#/definitions/RunEvent\","
                + "\"run\":{\"runId\":\"" + runId + "\",\"facets\":{"
                + "\"processing_engine\":{\"_producer\":\"" + PRODUCER + "\","
                + "\"_schemaURL\":\"https://openlineage.io/spec/facets/1-1-1/ProcessingEngineRunFacet.json\","
                + "\"version\":\"2.2.1\",\"name\":\"flink\"},"
                + "\"flink_job\":{\"_producer\":\"" + PRODUCER + "\",\"_schemaURL\":\"" + PRODUCER + "\","
                + "\"jobId\":\"" + jobId + "\",\"parallelism\":" + parallelism + "}}},"
                + "\"job\":{\"namespace\":\"" + namespace + "\",\"name\":\"" + job + "\",\"facets\":{\"jobType\":{"
                + "\"_producer\":\"" + PRODUCER + "\","
                + "\"_schemaURL\":\"https://openlineage.io/spec/facets/2-0-3/JobTypeJobFacet.json\","
                + "\"processingType\":\"STREAMING\",\"integration\":\"FLINK\",\"jobType\":\"JOB\"}}},"
                + "\"inputs\":[" + ins + "],"
                + "\"outputs\":[{\"namespace\":\"" + kafkaNs + "\",\"name\":\"" + output + "\"}]}";
        try {
            HttpResponse<String> r = HttpClient.newBuilder().connectTimeout(Duration.ofSeconds(5)).build().send(
                    HttpRequest.newBuilder(URI.create(url.replaceAll("/+$", "") + "/api/v1/lineage"))
                            .timeout(Duration.ofSeconds(10))
                            .header("Content-Type", "application/json")
                            .POST(HttpRequest.BodyPublishers.ofString(body)).build(),
                    HttpResponse.BodyHandlers.ofString());
            LOG.info("OpenLineage {} event for run {} -> HTTP {}", eventType, runId, r.statusCode());
        } catch (Exception e) {
            LOG.warn("OpenLineage {} event failed: {}", eventType, e.toString());
        }
    }
}
