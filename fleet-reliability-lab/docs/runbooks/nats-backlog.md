# NATS backlog

Symptom: JetStream consumer pending grows and freshness burns.

`nats` runs with `-js` and one replica. Check stream pending on `FLEET_TS`. Unpause the consumer. Do not raise replicas; this lab does not claim HA.
