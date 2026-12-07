# ingest-bridge crash

Symptom: `fleetlab_ingest_messages_total` stops increasing and devices go stale.

Restart the ingest-bridge process. It subscribes with `$share/ingest/` and a session expiry of 60 s. Invalid payloads are on `fleet.v1.dlq.bridge` and are not retried. Replay them with `dlq-replay` only after the payload is valid.
