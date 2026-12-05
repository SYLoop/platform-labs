package dev.platformlabs.rtdp.stream;

import java.math.BigDecimal;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.time.Instant;
import java.util.Map;
import java.util.SplittableRandom;
import java.util.TreeMap;
import java.util.concurrent.atomic.AtomicLong;
import java.util.concurrent.atomic.AtomicReference;
import org.apache.avro.Schema;
import org.apache.avro.generic.GenericData;
import org.apache.avro.generic.GenericRecord;
import org.apache.kafka.clients.admin.Admin;
import org.apache.kafka.clients.admin.NewTopic;
import org.apache.kafka.clients.producer.KafkaProducer;
import org.apache.kafka.clients.producer.ProducerConfig;
import org.apache.kafka.clients.producer.ProducerRecord;
import org.apache.kafka.common.serialization.ByteArraySerializer;

/**
 * Seeded high-volume payment event generator for the Flink scale test. Produces
 * Debezium-shaped envelopes encoded with the registered commerce.shop.payments value
 * schema (Apicurio wire format), so the job's decoding path is identical to the real
 * CDC topic. Event time advances by --step-us per event (synthetic replay of a long
 * history); one end marker per partition pushes the watermark past the last window.
 * Prints the expected per-window aggregates as a single JSON line ("EXPECTED {...}").
 *
 * With startEpochMs = 0 the generator runs live: event time = wall clock, rate limited
 * to 1e6 / stepUs events per second (used for the end-to-end latency phase).
 *
 * args: bootstrap registry topic partitions events seed stepUs startEpochMs [windowSeconds=60]
 */
public final class ScaleGenerator {
    private static final String[] METHODS = {"card", "bank_transfer", "wallet"};
    private static final String[] STATUSES = {"captured", "failed", "refunded"};

    private ScaleGenerator() {}

    public static void main(String[] a) throws Exception {
        String bootstrap = a[0];
        String registryUrl = a[1];
        String topic = a[2];
        int partitions = Integer.parseInt(a[3]);
        long events = Long.parseLong(a[4]);
        long seed = Long.parseLong(a[5]);
        long stepUs = Long.parseLong(a[6]);
        long startMs = Long.parseLong(a[7]);
        long windowMs = (a.length > 8 ? Long.parseLong(a[8]) : 60) * 1000;

        ApicurioAvro registry = new ApicurioAvro(registryUrl);
        int contentId = registry.latestContentId("commerce.shop.payments-value");
        Schema envelope = registry.schema(contentId);
        Schema value = envelope.getField("after").schema().getTypes().get(1);
        Schema source = envelope.getField("source").schema();

        java.util.Properties props = new java.util.Properties();
        props.put(ProducerConfig.BOOTSTRAP_SERVERS_CONFIG, bootstrap);
        props.put(ProducerConfig.KEY_SERIALIZER_CLASS_CONFIG, ByteArraySerializer.class.getName());
        props.put(ProducerConfig.VALUE_SERIALIZER_CLASS_CONFIG, ByteArraySerializer.class.getName());
        props.put(ProducerConfig.ACKS_CONFIG, "all");
        props.put(ProducerConfig.ENABLE_IDEMPOTENCE_CONFIG, "true");
        props.put(ProducerConfig.LINGER_MS_CONFIG, "20");
        props.put(ProducerConfig.BATCH_SIZE_CONFIG, String.valueOf(512 * 1024));
        props.put(ProducerConfig.COMPRESSION_TYPE_CONFIG, "lz4");
        props.put(ProducerConfig.BUFFER_MEMORY_CONFIG, String.valueOf(128L * 1024 * 1024));

        try (Admin admin = Admin.create(props)) {
            if (!admin.listTopics().names().get().contains(topic)) {
                admin.createTopics(java.util.List.of(new NewTopic(topic, partitions, (short) 1))).all().get();
            }
        }

        SplittableRandom rnd = new SplittableRandom(seed);
        Map<String, long[]> expected = new TreeMap<>();
        AtomicReference<Exception> failure = new AtomicReference<>();
        AtomicLong acked = new AtomicLong();
        long t0 = System.nanoTime();
        long lastEventMs = startMs;
        try (KafkaProducer<byte[], byte[]> producer = new KafkaProducer<>(props)) {
            boolean live = startMs == 0;
            for (long i = 0; i < events; i++) {
                long eventMs;
                if (live) {
                    long dueNs = t0 + i * stepUs * 1000;
                    long waitNs = dueNs - System.nanoTime();
                    if (waitNs > 1_000_000) {
                        Thread.sleep(waitNs / 1_000_000);
                    }
                    eventMs = System.currentTimeMillis();
                } else {
                    eventMs = startMs + (i * stepUs) / 1000;
                }
                lastEventMs = eventMs;
                String method = METHODS[rnd.nextInt(10) < 6 ? 0 : rnd.nextInt(1, 3)];
                int s = rnd.nextInt(100);
                String status = STATUSES[s < 85 ? 0 : (s < 95 ? 1 : 2)];
                long cents = rnd.nextLong(100, 50_000);
                long ws = Math.floorDiv(eventMs, windowMs) * windowMs;
                long[] agg = expected.computeIfAbsent(ws + "|" + method + "|" + status, k -> new long[2]);
                agg[0]++;
                agg[1] += cents;
                byte[] payload = ApicurioAvro.encode(contentId, envelope,
                        envelope(envelope, value, source, i + 1, method, status, cents, eventMs, "c"));
                producer.send(new ProducerRecord<>(topic, (int) (i % partitions), null,
                        Long.toString(i + 1).getBytes(StandardCharsets.UTF_8), payload), (md, ex) -> {
                    if (ex != null) failure.compareAndSet(null, ex);
                    else acked.incrementAndGet();
                });
                if (failure.get() != null) throw failure.get();
            }
            long markerMs = lastEventMs + 2 * windowMs;
            for (int p = 0; p < partitions; p++) {
                producer.send(new ProducerRecord<>(topic, p, null, "marker".getBytes(StandardCharsets.UTF_8),
                        ApicurioAvro.encode(contentId, envelope,
                                envelope(envelope, value, source, -1 - p, "card", "captured", 0, markerMs, "m"))));
            }
            producer.flush();
        }
        if (failure.get() != null) throw failure.get();
        double secs = (System.nanoTime() - t0) / 1e9;
        long total = 0;
        long cents = 0;
        StringBuilder sb = new StringBuilder("{\"topic\":\"" + topic + "\",\"seed\":" + seed + ",\"events\":" + events
                + ",\"acked\":" + acked.get() + ",\"produce_seconds\":" + String.format("%.2f", secs)
                + ",\"produce_events_per_sec\":" + Math.round(events / secs) + ",\"windows\":{");
        boolean first = true;
        for (Map.Entry<String, long[]> e : expected.entrySet()) {
            total += e.getValue()[0];
            cents += e.getValue()[1];
            sb.append(first ? "" : ",").append('"').append(e.getKey()).append("\":[")
                    .append(e.getValue()[0]).append(',').append(e.getValue()[1]).append(']');
            first = false;
        }
        sb.append("},\"total_count\":").append(total).append(",\"total_cents\":").append(cents).append('}');
        System.out.println("EXPECTED " + sb);
    }

    private static GenericRecord envelope(Schema envelope, Schema value, Schema source, long id, String method,
                                          String status, long cents, long eventMs, String op) {
        String ts = Instant.ofEpochMilli(eventMs).toString();
        GenericRecord v = new GenericData.Record(value);
        v.put("payment_id", id);
        v.put("order_id", id);
        v.put("method", method);
        v.put("card_last4", method.equals("card") ? "4242" : null);
        v.put("amount", ByteBuffer.wrap(BigDecimal.valueOf(cents, 2).unscaledValue().toByteArray()));
        v.put("status", status);
        v.put("risk_score", (int) (id % 100));
        v.put("created_at", ts);
        v.put("updated_at", ts);
        GenericRecord src = new GenericData.Record(source);
        for (Schema.Field f : source.getFields()) {
            if (f.schema().getType() == Schema.Type.STRING) src.put(f.name(), "scale-generator");
        }
        src.put("connector", "postgresql");
        src.put("db", "commerce");
        src.put("schema", "shop");
        src.put("table", "payments");
        src.put("ts_ms", eventMs);
        src.put("snapshot", "false");
        GenericRecord env = new GenericData.Record(envelope);
        env.put("after", v);
        env.put("source", src);
        env.put("op", op);
        env.put("ts_ms", eventMs);
        return env;
    }
}
