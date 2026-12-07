# Fleet Reliability Lab

A self-hosted lab for a simulated fleet: virtual MQTT devices, one ingest path into NATS JetStream, OpenSLO definitions converted to Pyrra burn-rate rules, and a local stand-in for PagerDuty. It does not claim production robotics experience, broker HA, or a live GCP or PagerDuty result.

The design and the corrections found while building are in [DESIGN.md](DESIGN.md). What landed, and what did not, is in [BUILD-REPORT.md](BUILD-REPORT.md). Measurements are in [TEST-REPORT.md](TEST-REPORT.md).

## What runs

`make up-core` starts single-node EMQX 6.3.3 and NATS 2.15.2 with JetStream on the `fleetlab` network. It does not start shared-services. The integration test publishes one telemetry message and checks the envelope on `fleet.v1.telemetry.lab.vdev-001`.

```bash
make test          # unit tests and the ROS mapper
make slo           # oslo, openslo2pyrra, promtool
make integration   # compose EMQX + NATS, MQTT -> NATS
```

`make up-core` sets the EMQX dashboard and MQTT password to fleetlab followed by a hyphen and dev. That is a lab default, not a credential for anything else.

## Gates

G-1 (GCP Pub/Sub) and G-2 (PagerDuty) are closed. Adapters and the reason are in [docs/gates.md](docs/gates.md). `PUBSUB_MODE=live` exits. Alertmanager points at `pd-sink`, whose responses are marked `not-pagerduty`.

## CI

`.github/workflows/fleet-reliability-lab.yml` runs on `fleet-reliability-lab/**`. The GitHub job starts EMQX and NATS only. Gazebo, EdgeX, the 30-minute soak, and a live Prometheus burn are not in that job. The burn drill is `promtool test rules`.
