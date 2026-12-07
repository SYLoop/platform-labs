# TEST-REPORT

Measured on the lab VM on 2026-12-07. Host was a small CPU-only VM. These are short runs. RTF was not measured.

## Unit and contract

`go test -race ./...` passes for fleetsim, ingest-bridge, contract, fleetstore, fleet-api, state-writer, pd-sink, chaosctl, openslo2pyrra, and dlq-replay. The ROS mapper unit test passes and does not import rclpy.

`oslo validate` (v0.13.0) accepts the four OpenSLO files. `promtool` 3.13.6 `check rules` accepts the generated rules. `promtool test rules tests/promtool/freshness_burn.test.yml` passes: at 20 minutes a 20% stale ratio fires the 7d `ErrorBudgetBurn` alerts for 14× critical (`short=1m`, `long=15m`), 7× critical (`short=8m`, `long=1h30m`), and 2× warning (`short=30m`, `long=6h`).

## MQTT to NATS

`go test -tags integration ./tests/integration` starts EMQX 6.3.3 and NATS 2.15.2 and publishes one telemetry payload.

- Subject `fleet.v1.telemetry.lab.vdev-001`
- Latency **748.716µs** (one message, localhost). The SLO target is 2 s.
- A second publish with the same seq produced no second NATS message within 500 ms.
- A `{` payload was delivered to `fleet.v1.dlq.bridge`.

Recorded in `evidence/mqtt-nats-latency.json`.

## Short fleetsim runs

`evidence/perf-short-run.json`. Duration flag 12 s. Not a 30-minute soak.

| Devices | Telemetry publishes (last sample) | FLEET_TS growth | fleetsim max RSS | EMQX spot sample |
|---|---:|---:|---:|---|
| 50 | 550 | 550 | 17852 KiB | 0.17% CPU, 293 MiB / 768 MiB |
| 200 | 2200 | 1650 | 32440 KiB | 48.31% CPU, 324.3 MiB / 768 MiB (one sample) |

550 telemetry messages in 12 s is about **46 messages/s** including connect time, and all 550 were stored. The 1 Hz target for 50 devices is 50 messages/s.

The 200-device run reused `vdev-001` through `vdev-050` inside the 2-minute dedupe window. FLEET_TS grew by 1650, which is 2200 minus the 550 telemetry messages those 50 devices had already published. Ingest across both runs: 2600 accepted, 650 duplicate, 0 clock skew. Accepted equals JetStream growth. This is not a dropped-message result and it is not S-B1's 30-minute hold.

## Not measured

- Real-time factor, LiDAR scan rate, Gazebo RSS.
- A percentile latency over a soak. The 749 µs figure is one message.
- EdgeX provision time.
- A PagerDuty incident id. `pd-sink` tests check HTTP 202 and the `not-pagerduty` header only.
