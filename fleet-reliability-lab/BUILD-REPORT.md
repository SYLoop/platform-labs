# BUILD-REPORT

Branch `wp5-build`. This is a lab build. It does not claim production robotics experience, EMQX HA, a live Pub/Sub topic, or a PagerDuty incident.

## Built

| Design section | What is in the tree, and what was run |
|---|---|
| §3 Simulator | `ros2/Dockerfile` builds `fleetlab-gz:8.16.0` from Ubuntu 24.04 plus the OSRF Noble `gz-harmonic` packages (gz-sim 8.16.0, gz-sensors 8.4.0). ROS 2 Jazzy is not installed. `ros2/worlds/lab_2robots.sdf` ran headless with CpuLidar and IMU. `gz_bridge.py` mapped pose text through `mapper.py` into EMQX. |
| §4 EdgeX | Official compose `docker-compose-no-secty` for 4.0.2 ran here. k3s is not installed. `deploy/k3s/edgex-values.yaml` was not applied. |
| §5 Broker | `docker-compose.yml` runs `emqx/emqx:6.3.3` as one node. No clustering. |
| §6 Contracts | JSON Schemas in `contracts/schemas/`, topic parsing in `internal/contract`. |
| §7 Ingest | `ingest-bridge` subscribes `$share/ingest/...` and publishes envelope v1 to JetStream. Pub/Sub `live` returns the G-1 error. |
| §8 fleetsim | Go simulator, 1 Hz telemetry, `lan-good` profile. The 30-minute 200-device run is in TEST-REPORT.md. |
| §9 Topology | Compose network `fleetlab`. |
| §11 OTel | Collector contrib 0.136.0 started with `observability/otel/config.yaml`. A smoke metric left the prometheus exporter without a device id. |
| §12 API | `fleet-api` and `state-writer` are in the e2e path in-process. Postgres is not on that path. |
| §13 SLOs | OpenSLO, `openslo2pyrra`, promtool, and a live Prometheus 3.13.6 burn. |
| §14 Incidents | `pd-sink` returns 202 and `not-pagerduty`. No routing key. |
| §15 Drill | promtool burn, plus the live 20% stale injection. |
| §17 CI | Path-filtered workflow. Gazebo, EdgeX, the soak, and the live burn stay lab-box checks. |

## Not built

- Nav2, a ROS graph, and a 4-robot world.
- Webots. T1–T4 did not fire on the 2-robot run.
- Gates G-1 and G-2. See `docs/gates.md`.
- Postgres wired into `state-writer`. The e2e twin is the in-memory store.
- `device-mqtt` in the EdgeX compose. The no-secty file does not include it.
- The 1× freshness warning's 45-minute `for` had not elapsed when the alerts were recorded. See TEST-REPORT.md.

## Honest negatives

The host is 4 vCPU and 15 GiB with no swap and no GPU. The design budget assumes 8 vCPU.

Container-to-container TCP was dropped by a legacy iptables FORWARD policy until the compose bridges were accepted there. The gateway therefore published from the host, using `docker exec` to read `gz topic`. EdgeX's own services could dial Postgres only after the same accept.

The design FOREACH that builds `{resource, value}` objects does not parse on EMQX 6.3.3. A value list does, and it republished four payloads. Named core-data resources were inserted with the core-data REST API.

`pause`, `reroute`, and `config_push` are not resources on the EdgeX profiles that were loaded. `desired_version` was not observed.
