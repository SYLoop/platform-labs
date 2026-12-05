package dev.platformlabs.rtdp.stream;

import java.time.Duration;
import java.util.Arrays;
import java.util.List;
import java.util.UUID;
import org.apache.flink.api.common.JobID;
import org.apache.flink.api.common.eventtime.WatermarkStrategy;
import org.apache.flink.api.common.functions.OpenContext;
import org.apache.flink.api.common.functions.RichMapFunction;
import org.apache.flink.connector.base.DeliveryGuarantee;
import org.apache.flink.connector.kafka.sink.KafkaRecordSerializationSchema;
import org.apache.flink.connector.kafka.sink.KafkaSink;
import org.apache.flink.connector.kafka.source.KafkaSource;
import org.apache.flink.connector.kafka.source.enumerator.initializer.OffsetsInitializer;
import org.apache.flink.core.execution.JobClient;
import org.apache.flink.metrics.Counter;
import org.apache.flink.streaming.api.datastream.SingleOutputStreamOperator;
import org.apache.flink.streaming.api.environment.StreamExecutionEnvironment;
import org.apache.flink.streaming.api.functions.sink.v2.DiscardingSink;
import org.apache.flink.streaming.api.windowing.assigners.TumblingEventTimeWindows;
import org.apache.flink.util.OutputTag;
import org.apache.flink.util.ParameterTool;
import org.apache.kafka.clients.producer.ProducerRecord;

/**
 * Streaming aggregate over the Debezium payments CDC topic: payments created per
 * 1-minute event-time window and (method, status), with bounded out-of-orderness
 * watermarks, allowed lateness, and a transactional (exactly-once) Kafka sink.
 */
public final class PaymentWindowJob {
    private PaymentWindowJob() {}

    public static void main(String[] args) throws Exception {
        ParameterTool p = ParameterTool.fromArgs(args);
        String bootstrap = p.get("bootstrap", "kafka:9092");
        List<String> topics = Arrays.asList(p.get("topics", "commerce.shop.payments").split(","));
        String output = p.get("output", "rtdp.agg.payments_1m");
        String group = p.get("group", "rtdp-flink-payments-1m");
        String registry = p.get("registry", "http://apicurio:8080");
        long windowSec = p.getLong("window-seconds", 60);
        long outOfOrderSec = p.getLong("out-of-orderness-seconds", 5);
        long latenessSec = p.getLong("allowed-lateness-seconds", 30);
        String jobName = p.get("job-name", "payments-window-agg");

        ensureTopic(bootstrap, output, p.getInt("output-partitions", 1));
        StreamExecutionEnvironment env = StreamExecutionEnvironment.getExecutionEnvironment();

        KafkaSource<PaymentEvent> source = KafkaSource.<PaymentEvent>builder()
                .setBootstrapServers(bootstrap)
                .setTopics(topics)
                .setGroupId(group)
                .setStartingOffsets(OffsetsInitializer.earliest())
                .setDeserializer(new PaymentDeserializer(registry))
                .setProperty("partition.discovery.interval.ms", "30000")
                .build();

        WatermarkStrategy<PaymentEvent> wm = WatermarkStrategy
                .<PaymentEvent>forBoundedOutOfOrderness(Duration.ofSeconds(outOfOrderSec))
                .withTimestampAssigner((e, ts) -> e.eventMs)
                .withIdleness(Duration.ofSeconds(30));

        OutputTag<PaymentEvent> late = new OutputTag<>("late-payments") {};

        SingleOutputStreamOperator<WindowResult> panes = env.fromSource(source, wm, "cdc-payments")
                .uid("cdc-payments-source")
                .filter(e -> !e.marker && (e.op.equals("c") || e.op.equals("r")))
                .uid("inserts-only")
                .keyBy(e -> e.method + "|" + e.status)
                .window(TumblingEventTimeWindows.of(Duration.ofSeconds(windowSec)))
                .allowedLateness(Duration.ofSeconds(latenessSec))
                .sideOutputLateData(late)
                .aggregate(new WindowAggregation.Sum(), new WindowAggregation.Emit())
                .uid("window-agg");

        panes.getSideOutput(late).map(new CountLate()).uid("late-counter")
                .sinkTo(new DiscardingSink<>()).uid("late-discard");

        KafkaSink<WindowResult> sink = KafkaSink.<WindowResult>builder()
                .setBootstrapServers(bootstrap)
                .setRecordSerializer((KafkaRecordSerializationSchema<WindowResult>) (r, ctx, ts) ->
                        new ProducerRecord<>(output, null, r.windowEnd, r.keyBytes(), r.toJson()))
                .setDeliveryGuarantee(DeliveryGuarantee.EXACTLY_ONCE)
                .setTransactionalIdPrefix(p.get("txn-prefix", jobName))
                .setProperty("transaction.timeout.ms", "600000")
                .build();
        panes.sinkTo(sink).uid("agg-sink");

        JobClient client = env.executeAsync(jobName);
        JobID id = client.getJobID();
        String runId = UUID.nameUUIDFromBytes(id.toHexString().getBytes()).toString();
        String ol = p.get("openlineage-url", System.getenv("OPENLINEAGE_URL"));
        String ns = p.get("openlineage-namespace", "real-time-data-platform");
        String olJob = "flink." + jobName;
        int par = env.getParallelism();
        Lineage.emit(ol, "START", ns, olJob, runId, bootstrap, topics, output, id.toHexString(), par);
        Lineage.emit(ol, "RUNNING", ns, olJob, runId, bootstrap, topics, output, id.toHexString(), par);
        try {
            client.getJobExecutionResult().get();
            Lineage.emit(ol, "COMPLETE", ns, olJob, runId, bootstrap, topics, output, id.toHexString(), par);
        } catch (Exception e) {
            Lineage.emit(ol, "ABORT", ns, olJob, runId, bootstrap, topics, output, id.toHexString(), par);
            throw e;
        }
    }

    /** The broker does not auto-create topics; create the output topic if it is missing. */
    static void ensureTopic(String bootstrap, String topic, int partitions) throws Exception {
        java.util.Properties props = new java.util.Properties();
        props.put("bootstrap.servers", bootstrap);
        try (org.apache.kafka.clients.admin.Admin admin = org.apache.kafka.clients.admin.Admin.create(props)) {
            if (!admin.listTopics().names().get().contains(topic)) {
                try {
                    admin.createTopics(List.of(new org.apache.kafka.clients.admin.NewTopic(topic, partitions, (short) 1)))
                            .all().get();
                } catch (java.util.concurrent.ExecutionException e) {
                    if (!(e.getCause() instanceof org.apache.kafka.common.errors.TopicExistsException)) {
                        throw e;
                    }
                }
            }
        }
    }

    static class CountLate extends RichMapFunction<PaymentEvent, PaymentEvent> {
        private transient Counter counter;

        @Override
        public void open(OpenContext ctx) {
            counter = getRuntimeContext().getMetricGroup().counter("lateEventsDropped");
        }

        @Override
        public PaymentEvent map(PaymentEvent e) {
            counter.inc();
            return e;
        }
    }
}
