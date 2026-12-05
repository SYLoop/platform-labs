package dev.platformlabs.rtdp.stream;

import com.fasterxml.jackson.databind.JsonNode;
import com.fasterxml.jackson.databind.ObjectMapper;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.Serializable;
import java.net.URI;
import java.net.http.HttpClient;
import java.net.http.HttpRequest;
import java.net.http.HttpResponse;
import java.nio.ByteBuffer;
import java.time.Duration;
import java.util.HashSet;
import java.util.Map;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;
import org.apache.avro.Schema;
import org.apache.avro.generic.GenericDatumReader;
import org.apache.avro.generic.GenericDatumWriter;
import org.apache.avro.generic.GenericRecord;
import org.apache.avro.io.BinaryDecoder;
import org.apache.avro.io.BinaryEncoder;
import org.apache.avro.io.DecoderFactory;
import org.apache.avro.io.EncoderFactory;

/**
 * Minimal Apicurio Registry v3 client for the wire format the Apicurio Avro converter
 * writes (magic byte 0 + 4-byte content id + Avro binary). Debezium envelopes reference
 * their Value/Source/transaction records by name, so references are parsed first.
 * Mirrors dataplatform/sink/registry.py.
 */
public final class ApicurioAvro implements Serializable {
    private static final long serialVersionUID = 1L;
    private final String base;
    private transient Map<Integer, Schema> schemas;
    private transient Map<Integer, GenericDatumReader<GenericRecord>> readers;
    private transient HttpClient http;
    private transient ObjectMapper json;
    private transient BinaryDecoder reuse;

    public ApicurioAvro(String registryUrl) {
        this.base = registryUrl.replaceAll("/+$", "") + "/apis/registry/v3";
    }

    private void init() {
        if (http == null) {
            http = HttpClient.newBuilder().connectTimeout(Duration.ofSeconds(10)).build();
            json = new ObjectMapper();
            schemas = new ConcurrentHashMap<>();
            readers = new ConcurrentHashMap<>();
        }
    }

    private String get(String path) {
        init();
        try {
            HttpResponse<String> r = http.send(
                    HttpRequest.newBuilder(URI.create(base + path)).timeout(Duration.ofSeconds(10)).GET().build(),
                    HttpResponse.BodyHandlers.ofString());
            if (r.statusCode() != 200) {
                throw new IllegalStateException("registry " + path + " -> HTTP " + r.statusCode());
            }
            return r.body();
        } catch (IOException e) {
            throw new IllegalStateException("registry " + path, e);
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
            throw new IllegalStateException(e);
        }
    }

    private JsonNode getJson(String path) {
        String body = get(path);
        try {
            return json.readTree(body);
        } catch (IOException e) {
            throw new IllegalStateException(e);
        }
    }

    private void parseReferences(int contentId, Schema.Parser parser, Set<String> seen) {
        for (JsonNode ref : getJson("/ids/contentIds/" + contentId + "/references")) {
            String name = ref.get("name").asText();
            if (!seen.add(name)) {
                continue;
            }
            String group = ref.hasNonNull("groupId") ? ref.get("groupId").asText() : "default";
            String path = "/groups/" + group + "/artifacts/" + ref.get("artifactId").asText()
                    + "/versions/" + ref.get("version").asText();
            parseReferences(getJson(path).get("contentId").asInt(), parser, seen);
            parser.parse(get(path + "/content"));
        }
    }

    public Schema schema(int contentId) {
        init();
        return schemas.computeIfAbsent(contentId, id -> {
            Schema.Parser parser = new Schema.Parser();
            parseReferences(id, parser, new HashSet<>());
            return parser.parse(get("/ids/contentIds/" + id));
        });
    }

    /** Content id of the latest version of an artifact (e.g. "commerce.shop.payments-value"). */
    public int latestContentId(String artifactId) {
        return getJson("/groups/default/artifacts/" + artifactId + "/versions/branch=latest").get("contentId").asInt();
    }

    public GenericRecord decode(byte[] payload) throws IOException {
        init();
        ByteBuffer buf = ByteBuffer.wrap(payload);
        byte magic = buf.get();
        if (magic != 0) {
            throw new IOException("unexpected magic byte " + magic);
        }
        int contentId = buf.getInt();
        GenericDatumReader<GenericRecord> reader =
                readers.computeIfAbsent(contentId, id -> new GenericDatumReader<>(schema(id)));
        reuse = DecoderFactory.get().binaryDecoder(payload, 5, payload.length - 5, reuse);
        return reader.read(null, reuse);
    }

    public static byte[] encode(int contentId, Schema schema, GenericRecord record) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream(256);
        out.write(0);
        out.write(ByteBuffer.allocate(4).putInt(contentId).array());
        BinaryEncoder enc = EncoderFactory.get().binaryEncoder(out, null);
        new GenericDatumWriter<GenericRecord>(schema).write(record, enc);
        enc.flush();
        return out.toByteArray();
    }
}
