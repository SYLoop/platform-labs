package dev.platformlabs.rtdp.stream;

import java.nio.charset.StandardCharsets;

/** One fired window pane: payments per (1-minute window, method, status). */
public class WindowResult {
    public long windowStart;
    public long windowEnd;
    public String method;
    public String status;
    public long count;
    public long amountCents;
    public int firing;            // 1 = on-time firing, >1 = late-data update of the same window
    public long lastIngestMs;     // max Kafka timestamp of the events in the pane
    public long emittedMs;        // processing time when the pane fired

    public WindowResult() {}

    public String key() {
        return windowStart + "|" + method + "|" + status;
    }

    public byte[] keyBytes() {
        return key().getBytes(StandardCharsets.UTF_8);
    }

    public byte[] toJson() {
        return ("{\"window_start\":" + windowStart + ",\"window_end\":" + windowEnd
                + ",\"method\":\"" + method + "\",\"status\":\"" + status + "\",\"count\":" + count
                + ",\"amount_cents\":" + amountCents + ",\"firing\":" + firing
                + ",\"last_ingest_ms\":" + lastIngestMs + ",\"emitted_ms\":" + emittedMs + "}")
                .getBytes(StandardCharsets.UTF_8);
    }
}
