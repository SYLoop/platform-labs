# BUILD-REPORT

Branch `wp5-build`. This is a lab build. It does not claim production robotics experience, EMQX HA, a Gazebo real-time factor, a live Pub/Sub topic, or a PagerDuty incident.

## Built

| Design section | What is in the tree |
|---|---|
| §3 Simulator | `ros2/src/ros2_mqtt_gateway/mapper.py` is a pure function with a unit test. `ros2/worlds/lab_2robots.sdf` names the CpuLidar plugin and was not executed. Gazebo and Webots were not started. |
| §4 EdgeX | `deploy/k3s/edgex-values.yaml` pins the 4.0.2 images and sets security off. It was not applied. `deploy/sql/001_fleetlab.sql` is the twin and registry DDL. No K3s. |
| §5 Broker | `docker-compose.yml` runs `emqx/emqx:6.3.3` as one node. ACL is `deploy/compose/acl.conf`. The shared-subscription match is the stripped filter `fleet/v1/+/+/#`. No clustering. |
| §6 Contracts | JSON Schemas in `contracts/schemas/`, topic parsing in `internal/contract`, a short AsyncAPI topic index. |
| §7 Ingest | `ingest-bridge` subscribes `$share/ingest/...`, validates, dedupes, and publishes envelope v1 to JetStream. The same envelope can be appended by the Pub/Sub adapter in `dry-run` or `fake`. `live` returns the G-1 error. |
| §8 fleetsim | Go simulator, 1..200 devices, 1 Hz telemetry, network shim, command state machine. Unit tests cover the shim and the state machine. |
| §9 Topology | Compose network `fleetlab` (not external `shared-net`). `deploy/compose/cluster-bridge.yml` is the overlay for `CLUSTER_BRIDGE_ADDR` and was not used. |
| §11 OTel | `observability/otel/config.yaml` drops `fleet.device_id` on the metrics pipeline. The collector was not started. |
| §12 API | `fleet-api` serves health and `POST /v1/devices/{id}/commands`, validates `command-v1`, and publishes the envelope. `state-writer` keeps the in-memory shadow and the freshness counters. |
| §13 SLOs | Four OpenSLO files, `tools/openslo2pyrra`, generated Pyrra objects and Prometheus rules. `oslo validate` and `promtool check rules` pass. |
| §14 Incidents | `pd-sink` implements `POST /v2/enqueue` and labels every response `not-pagerduty`. Alertmanager config routes critical to that URL. No routing key is committed. |
| §15 Drill | `chaosctl` refuses a target without `lab.fleet-reliability/owned=true` and refuses anything marked shared-services. `tests/promtool/freshness_burn.test.yml` is the injected 20% stale burn. |
| §17 CI | `.github/workflows/fleet-reliability-lab.yml` is path-filtered. The integration job is EMQX + NATS only. |

## Not built, or not run

- Gazebo Harmonic, Nav2, and the e2e sim path. RTF is not measured. T1–T4 were not evaluated, so the lab stays on the Gazebo choice.
- EdgeX spikes S-E1–S-E4. The 4.0 LTS end date is still unverified.
- A 30-minute soak and `make e2e-sim`.
- A live Prometheus burn on a clock. The drill is promtool.
- Gates G-1 and G-2. See `docs/gates.md`.
- Toxiproxy is pinned at `ghcr.io/shopify/toxiproxy:2.13.0` and was not started, so its manifest was not verified by a pull.
- Postgres is not wired into the running path. The store used by the unit tests is in memory.

## Honest negatives

The 200-device sample was 12 seconds and overlapped the dedupe window of the 50-device sample. It does not satisfy the S-B1 "hold 200 clients for 30 minutes" criterion. EMQX did boot without a licence file and the spot memory sample was 324.3 MiB of a 768 MiB limit.

The Jazzy apt vendor package is gz-sim 8.15.0, so the recipe `osrf/ros:jazzy-ros-base` plus `ros-jazzy-ros-gz` does not install CpuLidar even though OSRF Noble's own packages are 8.16.0 / 8.4.0.
