package dev.platformlabs.rtdp.stream;

/** One decoded payment change event (Flink POJO). */
public class PaymentEvent {
    public long eventMs;      // payment created_at (event time)
    public long ingestMs;     // Kafka record timestamp of the input event
    public String method;
    public String status;
    public long amountCents;
    public String op;         // Debezium op: c, r, u, d; "m" = scale-test end marker
    public boolean marker;

    public PaymentEvent() {}
}
