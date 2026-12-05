package dev.platformlabs.rtdp.stream;

import java.io.IOException;
import java.math.BigDecimal;
import java.math.BigInteger;
import java.nio.ByteBuffer;
import java.time.OffsetDateTime;
import org.apache.avro.generic.GenericRecord;
import org.apache.flink.api.common.serialization.DeserializationSchema;
import org.apache.flink.api.common.typeinfo.TypeInformation;
import org.apache.flink.connector.kafka.source.reader.deserializer.KafkaRecordDeserializationSchema;
import org.apache.flink.util.Collector;
import org.apache.kafka.clients.consumer.ConsumerRecord;

/** Decodes Debezium payment envelopes (Apicurio Avro) into {@link PaymentEvent}s. */
public class PaymentDeserializer implements KafkaRecordDeserializationSchema<PaymentEvent> {
    private static final long serialVersionUID = 1L;
    private final ApicurioAvro registry;

    public PaymentDeserializer(String registryUrl) {
        this.registry = new ApicurioAvro(registryUrl);
    }

    @Override
    public void open(DeserializationSchema.InitializationContext context) {}

    @Override
    public void deserialize(ConsumerRecord<byte[], byte[]> record, Collector<PaymentEvent> out) throws IOException {
        if (record.value() == null) {
            return; // tombstone
        }
        GenericRecord env = registry.decode(record.value());
        String op = String.valueOf(env.get("op"));
        GenericRecord row = (GenericRecord) (op.equals("d") ? env.get("before") : env.get("after"));
        if (row == null) {
            return;
        }
        PaymentEvent e = new PaymentEvent();
        e.op = op;
        e.marker = op.equals("m");
        e.ingestMs = record.timestamp();
        e.eventMs = OffsetDateTime.parse(row.get("created_at").toString()).toInstant().toEpochMilli();
        e.method = row.get("method").toString();
        e.status = row.get("status").toString();
        ByteBuffer amount = ((ByteBuffer) row.get("amount")).duplicate();
        byte[] unscaled = new byte[amount.remaining()];
        amount.get(unscaled);
        e.amountCents = new BigDecimal(new BigInteger(unscaled), 2).movePointRight(2).longValueExact();
        out.collect(e);
    }

    @Override
    public TypeInformation<PaymentEvent> getProducedType() {
        return TypeInformation.of(PaymentEvent.class);
    }
}
