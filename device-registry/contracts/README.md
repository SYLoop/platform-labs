# Device Registry contracts

- `openapi.yaml`: the HTTP API (OpenAPI 3.0.3).
- `events/device-event-v1.schema.json`: the NATS event envelope.

## NATS events

| Item | Value |
|---|---|
| Subject | `fleet.v1.<fleet_id>.<device_id>.events` |
| Event types | `registered`, `state-changed`, `decommissioned` |
| Payload | `device-event-v1` (JSON), `data` is the device after the write |
| Delivery | Core NATS, at most once. A publish is acknowledged by the server (flush), but not retried or persisted |

Conventions follow `fleet-reliability-lab/contracts/`: the `v1` version segment,
the `events` channel, the `event-v1` envelope fields (`schema_version`,
`device_id`, `ts`, `data`, `traceparent`). The lab's MQTT topic
`fleet/v1/{site}/{deviceId}/events` becomes the NATS subject above. A fleet
here is the tenant, not a site.

Subscribe to one fleet with `fleet.v1.<fleet_id>.>`, or to one device with
`fleet.v1.<fleet_id>.<device_id>.events`.

Subscribers must not treat events as a complete log. A publish failure does
not fail the write, so an event can be missing. Reconcile by reading the device
with `GET /v1/fleets/{fleet}/devices/{id}`. See `RUNBOOK.md`.
