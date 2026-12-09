# WP5 — Fleet Reliability Lab: design note

| | |
|---|---|
| Status | **Lab built on `wp5-build`** — contracts, fleetsim, ingest, compose, SLOs, and the promtool burn drill exist. Gazebo, EdgeX, and gates G-1 and G-2 were not exercised. |
| Date | 2026-12-06 design; build corrections 2026-12-07 |
| Package | WP5 (`docs/design-serve-gaps-plan.md` in `yansigit/agent-governance`, gaps 5–8). Neighbours: WP3 (OTel), WP4-GCP (Pub/Sub). |
| Target path | `SYProds/platform-labs/fleet-reliability-lab/` (directory did not exist on `main` when checked 2026-12-06) |
| Build start | After WP0.5 wave 2 merges |
| Provenance | Drafted on this box by OpenCode (glm-5.3, deepseek-v4.1-flash) and agy (`gemini-4-hydrogen`). Version/EOL/licence/limit claims re-checked 2026-12-06 (Verification record). Unverified items are **UNVERIFIED** and spiked. |

## 0. Decisions (stated once)

| Topic | Decision |
|---|---|
| High-fidelity sim | **Gazebo Harmonic + ROS 2 Jazzy**, headless, 2 then 4 robots, 2D LiDAR + IMU, no cameras. **Webots** only on §3 triggers. No Isaac Sim, no GPU. |
| Scale sim | **Go** `fleetsim`: 50–200 virtual MQTT 5 devices, network profiles, command/ack. |
| Broker | **`emqx/emqx:6.3.3` single node**. Since 5.9.0 EMQX is **BSL 1.1**, not open-source; the single-node grant fits. **No clustering / HA claims.** Partition = toxiproxy. Fallback: `5.9.4`, then Mosquitto 2.x. |
| Device management | **EdgeX 4.0.2** on K3s, **not KubeEdge**. Twin is `twin.device_shadow` in **shared Postgres**. EdgeX internal bus is a **dedicated Mosquitto**. |
| Ingest | `ingest-bridge`: MQTT `$share` → **NATS JetStream**; same envelope → **Pub/Sub** when G-1 opens. (EMQX has no NATS sink.) |
| Observability | OTel from day one (metrics → Prometheus, traces → Tempo). `fleet.device_id` never on metrics. No Loki in v1. |
| SLOs | **OpenSLO `openslo/v1`** authored; `openslo2pyrra` because Pyrra cannot ingest OpenSLO. Windows: **28d** production, **7d** game-day (≤1d forbidden). |
| Incidents | **PagerDuty Free** (user account = **GATE**). Grafana IRM compared. OnCall OSS **archived**. Postmortems in-repo (no PIR on Free). |
| Shared services | postgres, redis, minio, traefik **once** from `shared-services` on `shared-net`, loopback-only ports. |

Canonical names (this table wins any later conflict):

| Thing | Name |
|---|---|
| Components | `fleetsim`, `ingest-bridge`, `state-writer`, `fleet-api`, `ros2-mqtt-gateway`, `chaosctl`, `pd-sink`, `openslo2pyrra` |
| MQTT topics | `fleet/v1/{site}/{device_id}/{telemetry\|state\|events\|cmd\|cmd-ack\|config/desired\|config/reported\|status}` |
| Device classes | `robot_class` = `sim` (Gazebo via `ros2-mqtt-gateway`) or `virtual` (`fleetsim`) |
| Telemetry rates | virtual devices **1 Hz**; Gazebo robots **2 Hz** |
| NATS subjects | `fleet.v1.{channel}.{site}.{device_id}` |
| Ingest metric | `fleetlab_ingest_messages_total{outcome=accepted\|duplicate\|invalid\|error}` |
| SLOs | `fleet-api-availability` 99.9%/28d; `telemetry-ingest-success` 99.5%/28d; `telemetry-ingest-latency` 99% ≤ 2 s/28d; `device-freshness` 99%/7d (game-day) |
| Pyrra alert | `ErrorBudgetBurn{slo=…, severity=critical\|warning}` → Alertmanager: `critical` pages, `warning` tickets |
| Site / ids | lab site `lab`; `{site}` `^[a-z0-9][a-z0-9-]{1,15}$`; `{device_id}` `^[a-z0-9][a-z0-9-]{1,31}$` |

Corrections to the plan that matter: EMQX is BSL 1.1 from 5.9.0, not open-source (D-06); official new-user ROS/Gazebo pairing is now Lyrical+Jetty, we keep Jazzy+Harmonic to May 2029 (D-01); Pyrra cannot ingest OpenSLO (D-09); PagerDuty Free has no PIR and no native heartbeat (D-10, §14); Grafana OnCall OSS is archived.

Build corrections (verified 2026-12-07, also in the verification record below):

- OSRF Noble amd64 stable has `libgz-sim8` 8.16.0-1~noble and `libgz-sensors8` 8.4.0-1~noble. The ROS Jazzy vendor package `ros-jazzy-gz-sim-vendor` 0.0.13 describes gz-sim8 8.15.0, and stock `ros-jazzy-ros-gz` does not install CpuLidar. The lab image `fleetlab-gz:8.16.0` uses the OSRF Noble packages and does not install ROS 2 Jazzy. A 2-robot run measured mean RTF 1.000 over 15 one-minute buckets. T1–T4 did not fire. Four robots were not run. Webots stays off. Numbers are in TEST-REPORT.md.
- Grafana Cloud IRM free tier is 3 active IRM users per month (`grafana.com/pricing`, fetched 2026-12-07).
- Pyrra v0.10.2 renders the 7d 1× warning short window as **1h30m**, not 2h. The other 7d rows match this note (90m is written `1h30m`). The 28d table matches.
- Pyrra v0.10.2 duplicates latency rules when `total` is the `le="+Inf"` bucket. The generated latency total is `fleetlab_ingest_freshness_seconds_count`. A histogram `_count` equals the `+Inf` bucket.
- `oslo` v0.13.0 rejects an OpenSLO ratio that sets both `good` and `bad`. `telemetry-ingest-success` is authored as `bad` + `total` only.
- EMQX 6.3.3 file authorization matches a shared subscription after stripping `$share/{group}/`. The lab ACL allows `ingest-bridge` to subscribe to `fleet/v1/+/+/#`. The client still subscribes with `$share/ingest/`.
- EMQX 6.3.3 starts with the community single-node licence and no licence file. That is a boot check, not a 30-minute soak.
- The `high-latency` profile implements "rare" dropout as 5 s every 30 min.
- Compose uses a network named `fleetlab` so CI does not need `shared-services`. `deploy/compose/cluster-bridge.yml` is the overlay that publishes MQTT on `CLUSTER_BRIDGE_ADDR`.
- EdgeX 4.0 LTS end date remains **UNVERIFIED**.

## 1. Purpose, scope and claim boundary

WP5 is a self-hosted SRE lab for a **simulated** robot/edge fleet on one CPU-only 8 vCPU / 15 GB VM. It produces evidence (repos, reports, measured numbers), not production-robotics claims.

It proves, on this box, at a recorded commit, with pinned images: a telemetry path from 2–4 Gazebo robots and 50–200 virtual devices into one versioned contract; EdgeX device management beside that contract; SLOs authored in OpenSLO, converted to Pyrra, and wired to burn-rate alerts; and one scripted game-day whose timeline and postmortem land in `BUILD-REPORT.md`.

It never claims production robotics-fleet experience, Gazebo-vs-hardware fidelity, EMQX high availability, a verified EdgeX device cap at 200, a staffed 24/7 rota, or GCP parity until gate G-1 passes. Every unmeasured number is a **target** or is marked **to be measured**.

### 1.1 Gap mapping (`design-serve-gaps-plan.md`)

| Plan gap | WP5 coverage | Residual |
|---|---|---|
| 5 OpenTelemetry | OTel in every lab service; one trace crosses MQTT → NATS → Postgres → `fleet-api` (§11). WP3 reuses the collector conventions. | Lab scale only. |
| 6 PagerDuty / Grafana IRM | Alertmanager → PagerDuty Events API v2; IRM compared (§14); game-day with timeline + postmortem (§15). | Incident ID only after gate G-2. One human on call. |
| 7 Error budgets | OpenSLO → Pyrra dashboards and multi-window burn-rate alerts (§13). | Real burn-down export from a game-day; targets are lab targets. |
| 8 Robotics / IoT / edge fleets | Gazebo + ROS 2 (§3), `fleetsim` (§8), EMQX (§5), EdgeX (§4), failure injection (§15). | Simulated only. 200 devices is a target. |
| 2–3 GCP / Pub/Sub (via WP4-GCP) | Same envelope maps to Pub/Sub topics (§7). | Gate G-1. No GCP claim until the live test passes. |

### 1.2 Gates

| Gate | Who acts | What is blocked until it opens | What is built anyway |
|---|---|---|---|
| G-1 WP4-GCP | User creates a GCP project with billing | Live Pub/Sub ingest, any GCP operation claim | Local NATS path, `Sink` interface, contract tests, emulator tests |
| G-2 PagerDuty | User creates a Free account and delivers the Events API v2 routing key as a secret file (never committed) | A real PagerDuty incident ID in evidence | Alertmanager routes, local `pd-sink` (clearly labelled **not** PagerDuty evidence), postmortem template, dead-man's switch design |


## 2. Decision log (short form)

Full rationale is in the cited section. "Revisit" is the trigger to reopen the decision.

| ID | Decision | Revisit |
|---|---|---|
| D-01 §3 | Jazzy + Harmonic, not Lyrical + Jetty | After May 2029, or S-G1 fallback fires and we also outgrow Webots |
| D-02 §3 | Webots only on measurable triggers; no Isaac Sim | T1–T4 in S-G1 |
| D-03 §4 | EdgeX 4.0.2, not KubeEdge | S-E1/S-E2 fail |
| D-04 §4 | EdgeX bus = dedicated Mosquitto; EMQX rules for `edgex/#` | S-E2 rule syntax fails → small republisher |
| D-05 §4 | Shared Postgres via cluster-bridge; no OpenBao, no app-service, no second DB | Cluster-bridge unusable |
| D-06 §5 | EMQX 6.3.3 single-node BSL; no HA claims | S-B1 boot/licence failure → 5.9.4 then Mosquitto |
| D-07 §8 | Go `fleetsim` | None expected |
| D-08 §7 | `ingest-bridge` → NATS JetStream; same envelope to Pub/Sub | WP4 needs a contract change |
| D-09 §13 | OpenSLO source of truth; `openslo2pyrra` | Pyrra gains OpenSLO support |
| D-10 §14 | PagerDuty Free primary; OnCall OSS rejected | User cannot open G-2 |
| D-11 §9 | Compose primary; K3s for EdgeX only | Edge CRDs require more K8s |
| D-12 §13 | 28d + 7d SLO profiles; never ≤ 1d | Pyrra `Windows()` changes |


## 3. Simulator choice: Gazebo Harmonic + ROS 2 Jazzy

**Decision:** Gazebo Harmonic + ROS 2 Jazzy (headless) is primary. Webots is the pre-planned fallback, switched only by the triggers in §3.3. Gazebo carries **2–4 high-fidelity robots**. The 50–200-device fleet is `fleetsim`'s job.

Support (verified 2026-12-06): Jazzy May 2024–May 2029 (REP-2000, Noble Tier 1); Harmonic LTS Sep 2023–May 2029; Jetty LTS to May 2031; Ionic EOL Dec 2026. Official pair is Jazzy ↔ Harmonic (Jazzy + Jetty is incompatible). Upgrade path: Ubuntu 26.04 + Lyrical + Jetty, moved as a unit.

Selection was scored on headless CPU-only viability, Jazzy integration, support runway (both to May 2029), footprint, Nav2/plugin depth and licence; Gazebo wins on integration and runway, Webots is lighter but still needs OpenGL via Xvfb. Scores are judgements, not measurements.


### 3.1 Headless recipe and sensors

Base image: `osrf/ros:jazzy-ros-base`. Packages: `ros-jazzy-ros-gz`, `xvfb`. Env: `LIBGL_ALWAYS_SOFTWARE=1`, `OPENBLAS_NUM_THREADS=1`.

```bash
DISPLAY= gz sim -s -r --headless-rendering worlds/lab_2robots.sdf
# If EGL init fails, or a plugin forces ogre1:
xvfb-run -a -s "-screen 0 1024x768x24" gz sim -s -r --headless-rendering worlds/lab_2robots.sdf
```

Sensors: 2D LiDAR (360 samples, 10 Hz, tightened range, `<visualize>false`) + IMU (50 Hz). **No cameras, no 3D LiDAR.** Nav2: `use_composition:=True`, `headless:=True`. Ramp: 2 robots, then 4. Never more than 4 in Gazebo.

**LiDAR implementation (S-G1 step 0).** `CpuLidarSensor` landed in gz-sensors **8.4.0** (2026-12-02, PR #725) and the `CpuLidar` system in gz-sim **8.16.0** (2026-12-03, PR #4327, backport to gz-sim8). The OSRF Noble amd64 stable Packages index fetched 2026-12-07 lists `libgz-sim8` 8.16.0-1~noble, `libgz-sim8-plugins` 8.16.0-1~noble, `gz-sim8-cli` 8.16.0-1~noble, and `libgz-sensors8` 8.4.0-1~noble. Jammy amd64 `libgz-sim8` was still 8.15.0-1~jammy. ROS Jazzy's `ros-jazzy-gz-sim-vendor` 0.0.13-1noble.20261031.125555 describes gz-sim8 8.15.0, so `osrf/ros:jazzy-ros-base` plus `ros-jazzy-ros-gz` does not install CpuLidar. A sim image has to add the OSRF Noble apt repo, or use `gpu_lidar` on `llvmpipe`. The image that was run did the first of those. T1–T4 did not fire on the 2-robot run recorded in TEST-REPORT.md. That apt fact alone was never the Webots switch, and the measured run did not switch either. Four robots were not started.

### 3.2 `ros2-mqtt-gateway`

One rclpy process, **one MQTT 5 client per robot** (so LWT is per device). It consumes the ROS topic contract, not Gazebo specifics — a Webots switch is invisible downstream.

| ROS in | MQTT out | Mapping |
|---|---|---|
| `/robot_NN/odom` (`nav_msgs/Odometry`) | `fleet/v1/lab/sim-robot-NN/telemetry` (2 Hz) and `…/state` (on change + 30 s heartbeat) | `position.{x,y,heading}`, `robot_class=sim` |
| `/robot_NN/battery` (`sensor_msgs/BatteryState`) | same `telemetry-v1` object | `battery.{pct,voltage}` |
| `/robot_NN/diagnostics` | `error_flags` on telemetry; discrete `event-v1` on `…/events` | |
| `fleet/v1/lab/sim-robot-NN/cmd` | Nav2 actions (`pause`/`resume`/`reroute`) | acks on `…/cmd-ack` as `command-ack-v1` |
| LWT | `…/status` retained, `status-v1` | |

Example telemetry (conforms to §6):

```json
{"schema_version":1,"device_id":"sim-robot-01","robot_class":"sim","seq":120,"ts":"2026-12-06T12:00:00.500Z","uptime_ms":60000,"position":{"x":1.2,"y":3.4,"heading":90.0},"battery":{"pct":87.0,"voltage":24.1},"motor_temp_c":[31.2],"error_flags":[],"link":{"rssi":null,"latency_ms_hint":0},"fw_version":"v0.1.0"}
```

### 3.3 Fallback triggers (any one fires → switch to Webots)

Evaluated on a 15-minute baseline after mitigations. No judgement calls.

| ID | Trigger | Threshold |
|---|---|---|
| T1 | RTF | mean RTF < 0.70 over 15 min at 4 robots, or < 0.85 at 2 (`/clock` vs wall, 60 s buckets) |
| T2 | Sensor starvation | delivered `/scan` mean < 8.0 Hz for a 10 Hz LiDAR |
| T3 | Memory | sim + bridge + all Nav2 RSS > 12.5 GB, or any OOM/swap |
| T4 | Render instability | EGL/`llvmpipe` crash or hang at startup in ≥ 2 of 5 clean restarts |

If triggered: image becomes Webots R2025a + `ros-jazzy-webots-ros2`; launch `xvfb-run webots --batch --mode=realtime --no-rendering …`; ROS topic names and types stay identical; **nothing downstream changes**. Results go in `docs/spikes/S-G1.md`.

## 4. Device management: EdgeX Foundry 4.0.2

**Decision: EdgeX Foundry 4.0.2 (edgex-go v4.0.2, 2026-05-29, Apache-2.0). Not KubeEdge.**

Reasons: `device-mqtt` is a documented MQTT device service; EdgeX 4.0 defaults to PostgreSQL (reuse shared Postgres); core-metadata / core-data / core-command cover registry, readings and command dispatch; `core-keeper` replaced Consul; it runs on single-node K3s via `edgex-helm`. KubeEdge would solve cloud-to-many-edges WAN orchestration we do not have, needs CloudCore+EdgeCore workarounds on one VM, and would require a custom mapper for `fleetsim`.

EdgeX has **no native desired/reported twin**. The lab owns `twin.device_shadow` in shared Postgres, written by `state-writer`. Official RAM minimum is 1 GB; there is **no documented device cap** (200 is a target, spike S-E1).

Pinned images (Docker Hub tags verified 2026-12-06): `edgexfoundry/core-metadata:4.0.2`, `core-data:4.0.2`, `core-command:4.0.2`, `core-keeper:4.0.2`, `device-mqtt:4.0.2`. **OpenBao is not deployed** (compose `no-secty` / chart `edgex.security.enabled: false`): single-tenant, loopback-only box. **No app-service in v1** — ingest and the twin are lab components.

### 4.1 Topics and the EdgeX bridge

Devices speak **only** the canonical `fleet/v1/…` contract in §6. They never see an EdgeX topic. `device-mqtt` needs per-resource messages, so EMQX rules (not a custom mapper; rule-engine republish is not subject to client ACLs) fan out and map commands.

| Topic | Role |
|---|---|
| `edgex/incoming/data/{device_id}/{resource}` | `mirror-fleet-to-edgex` republishes bare values from `…/telemetry` |
| `edgex/command/{device_id}/{cmd}/set/{uuid}` | `device-mqtt` → rule `edgex-cmd-to-fleet` → canonical `cmd` with `command_id={uuid}` |
| `edgex/command/response/{uuid}` | rule `cmd-ack-to-edgex` from terminal `cmd-ack` |

Resources: `battery` ← `battery.pct`; `position` ← `position` (dropped when `null`); `motor_temp` ← `motor_temp_c`; `error_flags` ← `error_flags`. One device profile, `virtual-robot`, serves both classes. EdgeX `get` commands are **not wired in v1**; last-known readings come from core-data or `GET /v1/devices/{id}/twin`.

ACL isolation: device clients cannot publish or subscribe `edgex/#`. The `edgex-device-mqtt` user is scoped to `edgex/#` only. Exact ACL: §5.

Provisioning: `fleetsim provision` registers 50–200 devices in EMQX's built-in auth and, via core-metadata API, in EdgeX from the scenario file (idempotent).

### 4.2 Twin DDL (shared Postgres, database `fleetlab`, schema `twin`)

```sql
CREATE TABLE twin.device_shadow (
  device_id        text PRIMARY KEY,
  site             text NOT NULL,
  robot_class      text NOT NULL CHECK (robot_class IN ('sim','virtual')),
  desired          jsonb NOT NULL DEFAULT '{}',
  reported         jsonb NOT NULL DEFAULT '{}',
  desired_version  bigint NOT NULL DEFAULT 0,
  reported_version bigint NOT NULL DEFAULT 0,
  online           boolean NOT NULL DEFAULT false,
  last_seen_at     timestamptz,
  stale            boolean NOT NULL DEFAULT true,
  updated_at       timestamptz NOT NULL DEFAULT now()
);
-- Convergence inspection (alerting is a Prometheus rule on a gauge state-writer exports):
-- SELECT * FROM twin.device_shadow WHERE desired_version <> reported_version;
```

`state-writer` is the sole writer, consuming NATS (not MQTT). `desired` is updated from `fleet-api` config/command publishes; `reported` merges `state` + `config/reported`.

### 4.3 K3s and KubeEdge (documented, not built)

Single-node K3s, `--disable traefik`, Helm release `edgex` in namespace `edgex`, chart/app 4.0.2 pinned at build. `device-mqtt` reaches EMQX through the existing **cluster-bridge** pattern (`shared-services/docker-compose.cluster-bridge.yml`), extended to publish EMQX `:1883` on `CLUSTER_BRIDGE_ADDR` (loopback-equivalent, not a public bind). No `hostNetwork` workload is required.

KubeEdge would have needed CloudCore + EdgeCore on the same VM, `CHECK_EDGECORE_ENVIRONMENT=false`, kube-proxy workarounds, and a custom MQTT mapper. That is recorded so the rejection is evidence-backed, not built.

Spikes: **S-E1** provision 200 devices, last reading visible (pass: 200 registered, p99 metadata list < 2 s). **S-E2** EMQX `FOREACH` rule syntax on 6.3.3 (pass: four resources appear in core-data; else a 50-line republisher replaces the rule). **S-E3** `pause`/`reroute`/`config_push` round-trip, `desired_version` converges. **S-E4** RSS of the EdgeX release at 200 devices stays within the §10 budget.

## 5. Broker: EMQX single-node

Pin: `emqx/emqx:6.3.3` (Docker Hub 2026-11-11, linux/amd64 + arm64). Licence: BSL 1.1, Additional Use Grant allows production use of **one node** unless the work is offered to third parties as a hosted or embedded service; clustering requires a commercial licence; each version converts to Apache-2.0 four years after publication. This lab is a single-node, not-hosted use and fits the grant; **no HA is claimed**. Fallback: `5.9.4`, then Mosquitto 2.x (loses the rule engine; the mirror becomes a small Go republisher).

Listeners: MQTT 5 on `:1883` (lab-net + cluster-bridge), dashboard/API `:18083` loopback + Traefik. Anonymous access off. Prometheus scrape: `http://emqx:18083/api/v5/prometheus/stats` with basic auth (`prombot`); auth is on by default since 6.3.0. Toxiproxy sits in front of `:1883` for `fleetsim` and for chaos (FI-02/FI-10); Gazebo robots use the same path so a partition hits both classes.

### 5.1 Auth and ACL

Device credentials: username = client id = `device_id`, provisioned by `fleetsim provision` via the EMQX REST API (idempotent; secrets in shared Postgres, never committed). Service users: `ingest-bridge`, `edgex-device-mqtt`. `state-writer` and `fleet-api` have **no** MQTT user. `prombot` is HTTP-only.

```erlang
{allow, all, publish,   ["fleet/v1/+/${username}/telemetry",
                         "fleet/v1/+/${username}/state",
                         "fleet/v1/+/${username}/events",
                         "fleet/v1/+/${username}/cmd-ack",
                         "fleet/v1/+/${username}/config/reported",
                         "fleet/v1/+/${username}/status"]}.
{allow, all, subscribe, ["fleet/v1/+/${username}/cmd",
                         "fleet/v1/+/${username}/config/desired"]}.
%% EMQX 6.3.3 authorizes the filter after removing `$share/{group}/`.
%% The client still subscribes to `$share/ingest/...`. The ACL match is:
{allow, {user, "ingest-bridge"}, subscribe, ["fleet/v1/+/+/#"]}.
{allow, {user, "ingest-bridge"}, publish,   ["fleet/v1/+/+/cmd",
                                            "fleet/v1/+/+/config/desired"]}.
{allow, {user, "edgex-device-mqtt"}, subscribe, ["edgex/incoming/data/#",
                                                 "edgex/command/response/#"]}.
{allow, {user, "edgex-device-mqtt"}, publish,   ["edgex/command/#"]}.
{deny, all}.
```

Sessions: devices clean start, session expiry 0 s, keepalive 30 s; services expiry 60 s, keepalive 15 s. LWT: every device sets a retained QoS 1 will on `…/status` (`status-v1`, `reason=lwt`; `ts` is connect time — `state-writer` overwrites with broker event time). Graceful shutdown publishes `reason=graceful` before DISCONNECT.

### 5.2 Mirror rule (verify syntax at S-E2)

```sql
FOREACH
  [ {"resource": "battery",     "value": payload.battery.pct},
    {"resource": "position",    "value": payload.position},
    {"resource": "motor_temp",  "value": payload.motor_temp_c},
    {"resource": "error_flags", "value": payload.error_flags} ] AS r
DO
  nth(4, tokens(topic, "/")) AS device_id,
  r.resource AS resource,
  r.value AS value
INCASE
  r.value IS NOT NULL
FROM "fleet/v1/+/+/telemetry"
```

Republish to `edgex/incoming/data/${device_id}/${resource}` with payload `${value}`, QoS 0. `ingest-bridge` always consumes the **original** topic, so EdgeX is a parallel path. Capacity targets (to be measured, S-B1): 200 clients, ≈210 msg/s, p99 rule-engine added latency < 100 ms, RSS within the 768 MiB limit.


## 6. MQTT topic contracts

All device traffic crosses one broker: `emqx/emqx:6.3.3`, MQTT 5 only. `{site}` defaults to `lab`.

### 6.1 Topic tree

```
fleet/v1/{site}/{device_id}/
├── telemetry          # periodic readings, not retained
├── state              # retained twin snapshot
├── events             # discrete events
├── cmd                # cloud → device, never retained
├── cmd-ack
├── config/desired     # retained; published only by ingest-bridge
├── config/reported
└── status             # retained online/offline, LWT
```

| Topic suffix | Dir | QoS | Retain | Publisher | Subscribers | Rate (target) | Schema |
|---|---|---|---|---|---|---|---|
| `telemetry` | up | 0 | no | `ros2-mqtt-gateway` (`sim`) or `fleetsim` (`virtual`) | `$share/ingest/…`; EMQX rule → EdgeX | 2 Hz/robot; 1 Hz/virtual; ≈210 msg/s at 200+4 | `telemetry-v1` |
| `state` | up | 1 | yes | device | `$share/ingest/…` | on change + 30 s heartbeat | `state-v1` (telemetry core + `config_version`, `last_seq`) |
| `events` | up | 1 | no | device | `$share/ingest/…` | bursty | `event-v1` |
| `cmd` | down | 1 | no | `ingest-bridge` (from NATS) | the one device (ACL) | ≤ 1/s fleet | `command-v1` |
| `cmd-ack` | up | 1 | no | device | `$share/ingest/…`; rule `cmd-ack-to-edgex` | 1–2 per command | `command-ack-v1` |
| `config/desired` | down | 1 | yes | `ingest-bridge` | the one device | on change | `config-v1` |
| `config/reported` | up | 1 | no | device | `$share/ingest/…` | after apply | `config-v1` |
| `status` | up / LWT | 1 | yes | device; broker will on drop | `$share/ingest/…` | transitions | `status-v1` |

A reconnecting device catches up via retained `config/desired` and the next live command. A command past `ttl_ms` is acked `expired` and not executed.

### 6.2 Schemas (JSON Schema 2020-12)

Stored under `contracts/schemas/`, `additionalProperties: false`, `schema_version` const 1. `$id` base: `https://github.com/SYProds/platform-labs/raw/main/fleet-reliability-lab/contracts/schemas/`. `ts` and `issued_at` are RFC3339 date-time strings (clock-skew is tolerated; ordering is by `seq`).

**`telemetry-v1`** required: `schema_version`, `device_id`, `robot_class` (`sim`\|`virtual`), `seq` (uint32), `ts`, `uptime_ms`, `position` (null or `{x,y,heading}` with heading degrees `[0,360]`), `battery` `{pct,voltage}`, `motor_temp_c` (≤8 numbers), `error_flags` (subset of `battery_low`, `motor_overtemp`, `imu_fault`, `link_degraded`, `estop`, `obstacle_stuck`, `ota_failed`, `watchdog_reset`), `link` `{rssi, latency_ms_hint}` (`rssi` nullable), `fw_version` (`^v[0-9]+\.[0-9]+\.[0-9]+$`). Virtual devices set `position: null` and `motor_temp_c: []`.

```json
{"schema_version":1,"device_id":"vdev-017","robot_class":"virtual","seq":1842,"ts":"2026-12-06T18:00:00.123Z","uptime_ms":3600123,"position":null,"battery":{"pct":87.5,"voltage":24.1},"motor_temp_c":[],"error_flags":[],"link":{"rssi":-63,"latency_ms_hint":12},"fw_version":"v0.4.1"}
```

**`command-v1`** required: `command_id` (UUID), `type` (`pause`\|`resume`\|`reroute`\|`config_push`\|`reboot`\|`ota_stage`), `params` (≤16 keys), `issued_at`, `ttl_ms` (1_000–3_600_000), `traceparent` (`^[0-9a-f]{2}-[0-9a-f]{32}-[0-9a-f]{16}-[0-9a-f]{2}$`). `fleet-api` copies the inbound HTTP trace context.

```json
{"schema_version":1,"command_id":"7f9c24e8-3b17-4c22-9d0a-5e6f18a2b041","type":"pause","params":{},"issued_at":"2026-12-06T18:00:00.123Z","ttl_ms":30000,"traceparent":"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"}
```

**`command-ack-v1`** required: `command_id`, `status` (`received`\|`accepted`\|`rejected`\|`completed`\|`failed`\|`expired`), `ts`; optional `reason` (≤256).

```json
{"schema_version":1,"command_id":"7f9c24e8-3b17-4c22-9d0a-5e6f18a2b041","status":"completed","reason":"","ts":"2026-12-06T18:00:00.180Z"}
```

**`event-v1`** required: `device_id`, `event_type` (`collision`\|`estop_triggered`\|`low_battery`\|`geofence_exit`\|`ota_started`\|`ota_finished`\|`sensor_anomaly`\|`sim_crash_recovery`), `severity` (`info`\|`warning`\|`critical`), `ts`; optional `data`, `traceparent`.

```json
{"schema_version":1,"device_id":"sim-robot-01","event_type":"estop_triggered","severity":"warning","ts":"2026-12-06T18:00:00.200Z","data":{"source":"lidar","min_range_m":0.31}}
```

**`status-v1`** required: `device_id`, `state` (`online`\|`offline`), `ts`; optional `reason` (`lwt`\|`graceful`).

```json
{"schema_version":1,"device_id":"vdev-017","state":"offline","reason":"lwt","ts":"2026-12-06T17:00:00.000Z"}
```

**`config-v1`:** `{"schema_version":1,"config_version":<monotonic int>,"patch":{…≤16 keys},"desired_at"|"reported_at":<RFC3339>}`.

### 6.3 Delivery semantics

| Channel | QoS | Retain | Dedupe | MQTT 5 expiry |
|---|---|---|---|---|
| telemetry | 0 | no | `seq` gap detection only | 60 s |
| state | 1 | yes | latest-wins, `last_seq` monotonic | 0 |
| events | 1 | no | at-least-once | 300 s |
| cmd | 1 | no | device LRU of `command_id` (target 1024 / 10 min) | `ceil(ttl_ms/1000)` |
| cmd-ack | 1 | no | `(command_id, status)` 10 min | 300 s |
| config/desired | 1 | yes | apply iff `config_version` is newer | 0 |
| config/reported | 1 | no | `config_version` | 300 s |
| status | 1 | yes | latest-wins | 0 |

Commands set `response_topic=…/cmd-ack` and `correlation_data=command_id`. All publishes set `payload_format_indicator=1`, `content_type=application/json`, and user property `traceparent` when a span exists. Per-device order is by `seq`, never `ts`. Latency SLOs use `received_at` stamped by `ingest-bridge`. Telemetry with `|received_at − ts| > 2 s` increments `fleetlab_ingest_clock_skew_total` and is **not** dropped. Max payload (enforced): telemetry 4 KiB, cmd 16 KiB; broker `mqtt.max_packet_size=64 KiB`.

Shared subscriptions (ingest group):

```
$share/ingest/fleet/v1/+/+/telemetry
$share/ingest/fleet/v1/+/+/state
$share/ingest/fleet/v1/+/+/events
$share/ingest/fleet/v1/+/+/cmd-ack
$share/ingest/fleet/v1/+/+/config/reported
$share/ingest/fleet/v1/+/+/status
```

Client IDs: devices `dev-{site}-{device_id}`; services `svc-{name}-{replica}` (e.g. `svc-ingest-0`).

## 7. Ingest path contract

EMQX has no NATS sink, so `ingest-bridge` owns routing. A `Sink` interface publishes the **same envelope** to NATS JetStream today and to Google Pub/Sub when G-1 opens. NATS is lab-local: `nats:2.15.2-alpine`, `--jetstream`, single node, `replicas: 1`. No clustering claims.

### 7.1 Channel map

| Channel | MQTT suffix | NATS subject | Stream | Pub/Sub topic (G-1) |
|---|---|---|---|---|
| telemetry | `telemetry` | `fleet.v1.telemetry.{site}.{device_id}` | FLEET_TS (24 h, 2 GiB, dup 2 m) | `fleet-v1-telemetry` |
| state / status | `state` / `status` | `fleet.v1.{state\|status}.{site}.{device_id}` | FLEET_STATE (7 d, 512 MiB) | `fleet-v1-state` / `fleet-v1-status` |
| events | `events` | `fleet.v1.events.{site}.{device_id}` | FLEET_EVENTS (30 d, 1 GiB) | `fleet-v1-events` |
| cmd-ack | `cmd-ack` | `fleet.v1.cmdack.{site}.{device_id}` | FLEET_CMDACK (7 d, 256 MiB) | `fleet-v1-cmdack` |
| config/* | `config/desired` / `config/reported` | `fleet.v1.config.{desired\|reported}.{site}.{device_id}` | FLEET_CFG (30 d, 256 MiB) | `fleet-v1-config-*` |
| cmd (down) | `cmd` | `fleet.v1.cmd.{site}.{device_id}` | FLEET_CMD **workqueue** (7 d) | `fleet-v1-cmd` |
| DLQ | — | `fleet.v1.dlq.>` | FLEET_DLQ (30 d, 512 MiB) | per-topic `-dlq` |

All streams: file storage, replicas 1. Durable pull consumers: `ts-hot`, `sw-state`, `sw-events`, `sw-cmdack`, `sw-cfg` (owner `state-writer`, MaxDeliver 5, DLQ `fleet.v1.dlq.state-writer.*`); `bridge-cmd` (owner `ingest-bridge`, pulls FLEET_CMD and `fleet.v1.config.desired.>`). Pub/Sub: ordering key `device_id`, attributes `site,device_id,channel,seq,envelope_version,traceparent,mqtt_topic`, ack deadline 60 s, max 5 delivery attempts to the DLQ.

### 7.2 Envelope v1

```json
{
  "envelope_version": "1",
  "source": "fleetsim",
  "received_at": "2026-12-06T18:00:00.123Z",
  "mqtt_topic": "fleet/v1/lab/vdev-017/telemetry",
  "site": "lab",
  "device_id": "vdev-017",
  "channel": "telemetry",
  "seq": 1842,
  "payload": { "schema_version": 1, "device_id": "vdev-017", "robot_class": "virtual" },
  "trace": { "traceparent": "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01" }
}
```

Required: `envelope_version` (const `"1"`), `source`, `received_at`, `mqtt_topic`, `site`, `device_id`, `channel` (`telemetry`\|`state`\|`events`\|`cmd`\|`cmdack`\|`config.desired`\|`config.reported`\|`status`), `seq`, `payload`. Schema-invalid or unparsable topics go to `fleet.v1.dlq.bridge` and are MQTT-PUBACKed (poison is not retried). Envelope ≤ 128 KiB.

### 7.3 Delivery, backpressure, downlink

At-least-once plus idempotent sinks, keyed `(device_id, seq)` (commands keyed by `command_id`). The bridge requires a JetStream PublishAck **before** MQTT PUBACK. `Nats-Msg-Id: {device_id}:{channel}:{seq}:{ts_unix_nano}` (ts from the payload, because `seq` restarts with the device) is a 2-minute optimisation, not the guarantee. `telemetry_hot` uses `INSERT … ON CONFLICT DO NOTHING`; `device_state` applies only if incoming `seq` is newer. Redis `SET fleet:dedup:{channel}:{device_id}:{seq} NX EX 600` is best-effort and never blocks ACK.

Backpressure: per-worker queue 4096, PublishAsync cap 2048; when full the bridge stops PUBACKing and EMQX's inflight window (256) absorbs it. After MaxDeliver 5, the original envelope is published to the DLQ with `X-DLQ-Reason` headers and the original is ACKed so the stream does not stall. `tools/dlq-replay` lists/replays/drops.

Downlink: `POST /v1/devices/{id}/commands` inserts `command_log` (`pending`), publishes a `command-v1` envelope to FLEET_CMD, then `published` on JS PubAck. `ingest-bridge` pulls `bridge-cmd`, publishes MQTT QoS 1, and emits a synthetic broker-stage ack. Device `command-ack-v1` moves the row to `accepted`/`completed`/`failed`/`rejected`/`expired`. Sweeper (10 s): `published` older than 60 s or `sent` older than `ttl_ms` becomes `timeout`. `config/desired` uses the same path with MQTT retain=1.

### 7.4 Postgres (shared) and Redis

`state-writer` is the sole writer of uplink tables; `fleet-api` inserts `command_log` only.

```sql
CREATE TABLE device_registry (
  device_id text PRIMARY KEY, site text NOT NULL, robot_class text NOT NULL,
  enabled boolean NOT NULL DEFAULT true, labels jsonb NOT NULL DEFAULT '{}',
  created_at timestamptz NOT NULL DEFAULT now(), updated_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (site, device_id)
);
CREATE TABLE device_state (
  device_id text PRIMARY KEY REFERENCES device_registry(device_id) ON DELETE CASCADE,
  seq bigint NOT NULL, state jsonb NOT NULL, online boolean NOT NULL DEFAULT false,
  last_seen_at timestamptz NOT NULL, updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE telemetry_hot (
  device_id text NOT NULL, seq bigint NOT NULL, received_at timestamptz NOT NULL,
  payload jsonb NOT NULL, PRIMARY KEY (device_id, seq, received_at)
) PARTITION BY RANGE (received_at);  -- daily partitions, retain 7d (job in compose)
CREATE TABLE command_log (
  command_id uuid PRIMARY KEY, device_id text NOT NULL, type text NOT NULL,
  status text NOT NULL, payload jsonb NOT NULL,
  published_at timestamptz, acked_at timestamptz, created_at timestamptz NOT NULL DEFAULT now()
);
```

Redis keys (cache only): `fleet:state:{device_id}` last-known state; `fleet:dedup:…` as above. Twin shadow: §4.2.

## 8. Fleet simulator (`fleetsim`)

Go, not Python: one goroutine and one MQTT connection per device (failure isolation), compiled footprint, race detector and seeded RNG. One process holds 200 devices; `--shard i/N` splits ranges. Logical tick 100 ms. Client id `dev-{site}-{device_id}`.

States: `booting`, `idle`, `navigating`, `charging`, `faulted`, `offline`, `updating`. Physics-lite (defaults, not measured robot performance): waypoint following at 1.2–1.6 m/s, battery `SoC -= (P·dt/3600)/capacityWh`, motor temp first-order lag, fault hooks from the scenario file.

Network profiles are an in-process `net.Conn` shim (plus toxiproxy between process and broker for broker-side chaos):

| Profile | Latency mean/jitter | Loss | Cap | Dropout / reconnect |
|---|---|---|---|---|
| `lan-good` | 5 ms / 2 ms | 0% | none | none / none |
| `wifi-warehouse` | 40 ms / 20 ms | 1% | 2 Mbit/s | 2 s every 5 min / exp backoff 1–16 s |
| `lte-marginal` | 120 ms / 80 ms | 3% | 500 kbit/s | 10 s every 3 min / exp backoff 1–32 s |
| `high-latency` | 600 ms / 100 ms | 0.5% | 250 kbit/s | 5 s every 30 min (the lab's "rare") / 2–16 s |
| `flaky-dropout` | 80 ms / 40 ms | 2% | 1 Mbit/s | 30–90 s every 2 min / 1–64 s |

Reconnect-storm mode: N% of devices drop together, then reconnect with or without jitter; the sim records reconnect time as a histogram (`fleetsim_reconnect_seconds`). Commands: validate `command-v1`, ack `received` → `accepted` → `completed` (or `rejected`/`expired`/`failed`); idempotent on `command_id`. `ota_stage` simulates download progress, a configurable failure %, and rollback. Determinism: scenario `seed` plus shard-derived subseeds; events fire on logical ticks.

OTel metrics (no `device_id` label): `fleetsim_devices_connected`, `fleetsim_messages_published_total{channel,outcome}`, `fleetsim_publish_latency_seconds`, `fleetsim_reconnects_total`, `fleetsim_reconnect_seconds`. Targets (to be measured): 200 devices × 1 Hz + heartbeats ≈ 207 msg/s, ≤1.0 vCPU, ≤400 MiB.

## 9. Topology

Shared services come from `platform-labs/shared-services` and are never started by WP5. The checked-in compose file uses its own network, `fleetlab`, so the MQTT-to-NATS test does not require `shared-net`. Compose is primary; K3s is EdgeX only. Tempo is the trace store; Jaeger and Loki are not in v1 (logs: Docker `json-file`, 3×50 MB). Shared-services Traefik has the dashboard **off** and does **not** publish `:8080`.

| Service | Image / pin | Host bind (127.0.0.1) | Health |
|---|---|---|---|
| postgres / redis / minio / traefik | `pgvector/pgvector:pg16`, `redis:7-alpine`, `chainguard/minio:latest`, `traefik:v3` (shared-services limits: 1.0/1 GiB, 0.5/256 MiB, 0.5/512 MiB, 0.25/128 MiB) | 5432, 6379, 9000–9001, 80 | `pg_isready` / `PING` / MinIO live / Traefik ping |
| emqx | `emqx/emqx:6.3.3` | 1883, 18083 | `emqx ctl status` |
| toxiproxy | `ghcr.io/shopify/toxiproxy` — pin at build | 8474, 1884 | `/version` |
| nats | `nats:2.15.2-alpine` (`-js`) | 4222, 8222 | `/healthz` |
| ingest-bridge, fleet-api, state-writer, fleetsim, chaosctl | build from this repo (git SHA) | API 8080; chaosctl 8081; others internal | `/healthz` |
| ros2-mqtt-gateway, gazebo-sim, nav2-robots | Jazzy / Harmonic images, digest pinned at build | none (host DDS for sim) | `ros2 node list` / `gz topic -l` |
| otel-collector, prometheus, alertmanager, grafana, tempo | official images, pin at build | 4317/4318, 9090, 9093, 3000, 3200 | respective `/-/healthy` or `/ready` |
| pyrra-filesystem, pyrra-api | `ghcr.io/pyrra-dev/pyrra:v0.10.2` (manifest 200 on 2026-12-06) | 9091 | `/healthz` |
| k3s + EdgeX 4.0.2 | k3s version and chart pinned at build | 6443 (API, loopback) | `kubectl get --raw /readyz` |

Traefik hostnames (DNS `*.fleetlab.localhost` → loopback): `api`, `grafana`, `prometheus`, `alertmanager`, `pyrra`, `emqx` (dashboard), `minio`. EdgeX is port-forwarded (`make edgex-ui`). K3s is installed with `--disable traefik`. EdgeX uses **shared Postgres** (database `edgexcore`) via `docker-compose.cluster-bridge.yml`, which is also extended to publish EMQX 1883 on `CLUSTER_BRIDGE_ADDR`.

Profiles: `core`, `sim`, `obs`, `edge`, `full` (make alias). Make targets: `up-core`, `up-sim`, `up-obs`, `up-edge`, `up-full`, `down`, `clean`, `load TIER=…`, `chaos SCENARIO=…`, `slo`, `budget`, `urls`.

## 10. Resource budget (8 vCPU / 15 GB, CPU-only)

All figures are **target limits**, not measurements. Memory is the binding constraint. CPU may overcommit; memory may not. Hard gate: container RSS ≤ **12 GiB**, leaving ≥ 2.5 GiB for kernel, page cache and burst.

| Layer | Component | CPU | Mem (MiB) |
|---|---|---:|---:|
| shared | postgres / redis / minio / traefik | 1.00 / 0.50 / 0.50 / 0.25 | 1024 / 256 / 512 / 128 |
| core | emqx / toxiproxy / nats | 0.50 / 0.10 / 0.25 | 768 / 64 / 384 |
| core | ingest-bridge / fleet-api / state-writer | 0.25 × 3 | 192 × 3 |
| core | fleetsim / chaosctl / ros2-mqtt-gateway | 0.50 / 0.10 / 0.25 | 384 / 64 / 256 |
| sim | gazebo-sim / nav2-robots | 1.50 / 1.00 | 1536 / 1024 |
| obs | otel / prom / am / grafana / pyrra×2 / tempo | 0.30 / 0.50 / 0.10 / 0.30 / 0.20 / 0.30 | 384 / 768 / 96 / 384 / 192 / 384 |
| edge | k3s / edgex-core / device-mqtt | 0.50 / 1.00 / 0.15 | 768 / 1280 / 192 |
| **Full total** | | **10.55** | **11,424** |

| Tier | Fleet | Sim | Profiles | Mem limit | Target RSS (to measure) |
|---|---|---|---|---:|---:|
| 0 smoke | 20 devices, 1 Hz | none | core+obs | 6,624 MiB | 4.5–5.5 GiB |
| 1 | 50 devices, 1 Hz | 2 robots | core+sim+obs | 9,184 MiB | 7–8 GiB |
| 2 | 200 devices, 1 Hz | 4 robots, reduced sensor rate | full | 11,424 MiB | 9.5–11 GiB |

CPU full-profile 10.55 vCPU on 8 vCPU is a deliberate ~1.3× overcommit; target actual CPU at tier-2 is ≤ 6.4 vCPU. If the 12 GiB RSS gate fails, the fallback is tier-1 plus 200 devices with sim disabled — not a claim that the full stack fits. `make budget TIER=… DURATION=15m` samples `docker stats` and cAdvisor every 5 s to `evidence/budget/<tier>-<sha>-<ts>.csv`. Accept a budget only after three consecutive runs on this VM.


## 11. OpenTelemetry from day one

One collector, `otel-collector`. Traces go to Tempo; metrics are scraped by Prometheus from the collector's Prometheus exporter (not remote-write — keeps the lab consistent with a single Prometheus and avoids a remote-write auth surface). Logs stay on the Docker json-file driver in v1.

Resource attributes: `service.name`, `service.namespace=fleetlab`, `service.version` (git SHA), `deployment.environment`, `fleet.site`, `fleet.robot_class`. **`fleet.device_id` is allowed on traces and logs only.** The collector's metrics processor deletes it; SDK helpers must refuse it.

Trace context: W3C `traceparent` as an MQTT 5 user property → NATS header → `state-writer` / `fleet-api` span. Default sampler: parent-based, 10% otherwise (100% during a game-day). Go services use the official OTel SDK with the collector's OTLP endpoint `otel-collector:4317`.

Metric names (units in parentheses): `fleetsim_devices_connected` (1), `fleetsim_messages_published_total` ({msg}), `fleetsim_publish_latency_seconds` (s), `fleetsim_reconnects_total` (1), `fleetlab_ingest_messages_total` ({msg}), `fleetlab_ingest_freshness_seconds` (s), `fleetlab_ingest_seq_gaps_total` (1), `fleetlab_state_writes_total` ({write}), `fleetlab_commands_total` ({cmd}), `fleetlab_command_ack_latency_seconds` (s), plus `http_server_request_duration_seconds` on `fleet-api`. WP3 reuses this collector config, attribute set, and the MQTT/NATS propagation convention.

Collector (`otel/opentelemetry-collector-contrib`, pin at build): OTLP :4317/:4318 in; `memory_limiter` 256 MiB + batch + resource (`service.namespace=fleetlab`); drop `fleet.device_id` on the metrics pipeline; exporters Prometheus `:8889` (scraped by the lab Prometheus) and OTLP to Tempo. Config lives in `observability/otel/`.

## 12. Fleet API and SLI queries

`fleet-api` (Go), Traefik `api.fleetlab.localhost`:

| Method | Path | Role |
|---|---|---|
| GET | `/v1/devices`, `/v1/devices/{id}`, `/v1/devices/{id}/twin` | inventory and twin |
| POST | `/v1/devices/{id}/commands` | enqueue `command-v1` |
| GET | `/v1/commands/{id}`, `/v1/fleet/summary` | command status, counts |
| GET | `/healthz`, `/readyz` | process up; Postgres + NATS reachable |

| SLI | Target | Good | Total |
|---|---|---|---|
| `fleet-api-availability` | 99.9% | `sum(rate(http_server_request_duration_seconds_count{job="fleet-api",status_code!~"5.."}[5m]))` | same without the status filter. 4xx is good. |
| `telemetry-ingest-success` | 99.5% | `sum(rate(fleetlab_ingest_messages_total{job="ingest-bridge",outcome=~"accepted\|duplicate"}[5m]))` | all outcomes |
| `telemetry-ingest-latency` | 99% ≤ 2 s | `sum(rate(fleetlab_ingest_freshness_seconds_bucket{job="ingest-bridge",le="2"}[5m]))` | `le="+Inf"` (confirm the bucket serialises as `"2"`, not `"2.0"`) |
| `device-freshness` (game-day, 7d) | 99% seen < 30 s | gauge ratio exported by `state-writer`: devices with `now-last_seen_at < 30s` over registered enabled devices | — |

## 13. SLOs, error budgets and burn-rate alerts

OpenSLO `openslo/v1` under `observability/slo/openslo/` is the source of truth (`oslo` v0.13.0 validates). Pyrra v0.10.2 cannot ingest it. `tools/openslo2pyrra` generates `pyrra.dev/v1alpha1` objects; `pyrra generate` (filesystem mode) emits recording and burn-rate rules. Percentages below are **lab targets**.

Shape (verified against the OpenSLO v1 spec: `indicator.spec.ratioMetric` with `good`+`total` or `bad`+`total`, never an `errors` key; `objectives[].target`; rolling window; `budgetingMethod: Occurrences`). The ingest-success SLO uses an explicit `bad` selector because a regex `good` cannot be mechanically inverted.

```yaml
# observability/slo/openslo/fleet-api-availability.yaml
apiVersion: openslo/v1
kind: Service
metadata: { name: fleet-api }
spec: { description: HTTP API for fleet commands and device state. }
---
apiVersion: openslo/v1
kind: SLO
metadata: { name: fleet-api-availability }
spec:
  service: fleet-api
  budgetingMethod: Occurrences
  timeWindow: [{ duration: 28d, isRolling: true }]
  indicator:
    metadata: { name: fleet-api-availability-ratio }
    spec:
      ratioMetric:
        good:
          metricSource: { type: Prometheus, spec: { query: 'sum(rate(http_server_request_duration_seconds_count{job="fleet-api",status_code!~"5.."}[5m]))' } }
        total:
          metricSource: { type: Prometheus, spec: { query: 'sum(rate(http_server_request_duration_seconds_count{job="fleet-api"}[5m]))' } }
  objectives: [{ target: 0.999 }]
```

`telemetry-ingest-success` (target 0.995): `bad` = `outcome=~"invalid|error"`, `total` = all, metric `fleetlab_ingest_messages_total{job="ingest-bridge"}`. `accepted|duplicate` is the complement of that bad selector. `oslo` v0.13.0 rejects a file that sets both `good` and `bad`. `telemetry-ingest-latency` (target 0.99): `good` = `fleetlab_ingest_freshness_seconds_bucket{job="ingest-bridge",le="2"}`. The OpenSLO total is the `le="+Inf"` bucket; `openslo2pyrra` rewrites that to `fleetlab_ingest_freshness_seconds_count` because Pyrra v0.10.2 emits duplicate rules for a `+Inf` total. A histogram `_count` equals the `+Inf` bucket. The game-day freshness SLO uses `duration: 7d`.

Converter: Prometheus + single-objective ratio SLOs only; refuses composites, thresholdMetric, windows other than 7d/28d, and non-canonical PromQL. Target `0.999` becomes Pyrra `spec.target: "99.9"` (string). Field names are verified against the v0.10.2 CRD at spike S-P1. For ingest-success, `indicator.ratio.errors.metric` is the `bad` selector (not an inversion of `good`).

Pyrra `Windows()` in v0.10.2 `slo/rules.go` (verified), scaled by `sloWindow/28d`, rounded to 1 minute. Alert name is always `ErrorBudgetBurn`, labels `slo`, `short`, `long`, `severity`, `exhaustion`.

| Profile | severity | factor | long | short | `for` |
|---|---|---|---|---|---|
| 28d (verified) | critical | 14× | 1 h | 5 m | 2 m |
| 28d | critical | 7× | 6 h | 30 m | 15 m |
| 28d | warning | 2× | 1 d | 2 h | 1 h |
| 28d | warning | 1× | 4 d | 6 h | 3 h |
| 7d (pyrra generate v0.10.2) | critical | 14× | 15 m | 1 m | 1 m |
| 7d | critical | 7× | 1h30m | 8 m | 4 m |
| 7d | warning | 2× | 6 h | 30 m | 15 m |
| 7d | warning | 1× | 1 d | 1h30m | 45 m |

Windows ≤ 1 d collapse short windows to 0 m and are forbidden. Alertmanager routes `severity=critical` to page and `severity=warning` to ticket, inhibiting the ticket while a page for the same `slo` is firing.

Game-day sizing: a 99.5% SLO at 14× burns when both the long and short windows exceed a 7% error ratio. Killing 20% of devices does **not** move `telemetry-ingest-success` (volume drops, the ratio of accepted messages need not). That is why `device-freshness` exists: 20% stale against a 1% budget is a 20× burn and should page on the 7d 14× window within a few minutes (to be measured). CI: `oslo validate` → `openslo2pyrra` → `promtool check rules` → `promtool test rules`. Burn-down evidence: Prometheus range query + Pyrra API export under `evidence/<run-id>/pyrra/`.

## 14. Incident workflow

**Primary: PagerDuty Incident Management Free** ($0/year, pricing page fetched 2026-12-06): 5 users, 1 on-call schedule, 1 escalation policy, email + push included, 100 SMS/phone per month, Incident Timeline (3 months), Global Integration Key, routing/service rules, dedup, alert severity. **No Post-Incident Reviews** (Professional and up) — postmortems live in `docs/postmortems/`. Event Orchestration cache variables are not in Free, so there is no native PD heartbeat.

Events API v2: `POST https://events.pagerduty.com/v2/enqueue` → 202; `routing_key`, `event_action` (`trigger`\|`acknowledge`\|`resolve`), `dedup_key`, `payload.{summary≤1024, source, severity, custom_details}`, optional `links`; max 512 KiB. Alertmanager `pagerduty_configs.routing_key_file` targets this API. The routing key is a secret file, never committed (**gate G-2**). Until G-2 opens, receiver `pagerduty-page` points at local `pd-sink` (Events API v2 shape, stores incidents, labelled **not** PagerDuty evidence).

Escalation, stated honestly: one human, one level, push + email first; SMS used at most once per build to prove the path, because of the 100/month cap. `chaosctl` records the PD incident ID (copied from the UI — Events API v2 does not return it) into the run timeline and will not close a game-day whose page-expected step lacks one, unless the run is flagged `sink-only`.

Dead-man's switch: Prometheus `Watchdog` (`expr: vector(1)`) is sent every 50 s to an **external** heartbeat (Healthchecks.io or equivalent) which POSTs `trigger` to Events API v2 on a missed ping. Verify by silencing Watchdog and confirming a PD (or pd-sink) incident, then restoring.

Compared alternative: Grafana Cloud IRM Free — OnCall + Incident + PIR + a native heartbeat. The pricing page fetched 2026-12-07 lists the free tier as **3 active IRM users per month** (https://grafana.com/pricing/, Incident Response & Management). Grafana OnCall OSS entered maintenance 2025-03-11 and the repo was archived 2026-03-24; **do not use it**. If G-2 does not open: use IRM if the user creates that account; otherwise `pd-sink` only, and the BUILD-REPORT says PagerDuty was not exercised.

## 15. Failure injection and game-day

`chaosctl` refuses any target without label `lab.fleet-reliability/owned=true`. It never stops, pauses or restarts a **shared-services** container (Postgres is reachable only through the lab's toxiproxy path). Every run writes `evidence/<run-id>/timeline.jsonl`.

| ID | Failure | Mechanism | Detection (logical name → `ErrorBudgetBurn` where relevant) | Abort |
|---|---|---|---|---|
| FI-01 | Kill 20% of virtual devices | fleetsim admin | `device-freshness` fast burn | resume-all |
| FI-02 | Partition the broker | toxiproxy / iptables between clients and EMQX | ingest freshness + latency burns | delete toxics / rules |
| FI-03 | Broker restart / reconnect storm | `docker restart emqx`; jitter off | connection churn; freshness | restore jitter |
| FI-04 | Drain a Gazebo robot battery | fleetsim/gateway hook | `low_battery` event; device stale if it quiets | restore SoC |
| FI-05 | Clock skew on a device group | fleetsim offset | `fleetlab_ingest_clock_skew_total` | reset clocks |
| FI-06 | Poison telemetry | invalid JSON / schema | `outcome=invalid`; DLQ | stop injector |
| FI-07 | ingest-bridge crash loop | `docker kill` on a 15 s period | restart count; freshness | stop loop |
| FI-08 | NATS backlog | pause consumer, raise publish rate | JetStream pending; freshness | unpause |
| FI-09 | Postgres slowdown | toxiproxy latency on the lab path **only** | API burn | remove toxic |
| FI-10 | High-latency site profile | toxiproxy / netem on one site | latency burn | remove toxic |
| FI-11 | Command storm | burst `POST /commands` | ack latency; API burn | stop burst |
| FI-12 | Duplicate delivery | replay MQTT / NATS | `outcome=duplicate` (must stay good) | stop replay |
| FI-13 | OTel collector down | stop collector | scrape stale; Watchdog independent | restart collector |
| FI-14 | Alert route broken | stop Alertmanager or bad key; Watchdog | external heartbeat pages | restore |
| FI-15–17 | EdgeX metadata pause / device-mqtt pause / corrupt profile | `kubectl` on labelled EdgeX pods | EdgeX readings gap; twin still fed by `state-writer` | restart / restore profile |

Game-day outline (one human is incident commander, comms and operator; scripts do the injecting): pre-flight (`make slo`, Watchdog green, budget snapshot); T+00 FI-01; T+08 FI-02; T+20 FI-04; expect a `device-freshness` page by ~T+12 (log `detection_miss` if not — never invent a success); acknowledge and resolve the PD incident; export Grafana / Pyrra / PromQL / logs / host `docker stats` into `evidence/<run-id>/`; stop conditions (RSS > 12 GiB, or unrecoverable shared-services). Postmortem template in `docs/postmortems/` (summary, impact, SLO budget consumed, timeline, detection, root cause, what went well/badly, action items, **honest negatives**, evidence links). Top runbooks: broker partition, ingest-bridge crash, NATS backlog, mass disconnect, API 5xx, freshness burn.

## 16. Repository layout

```
platform-labs/fleet-reliability-lab/
├── README.md, DESIGN.md, BUILD-REPORT.md, TEST-REPORT.md, Makefile
├── docker-compose.yml                  # joins external shared-net; profiles core/sim/obs
├── .github/workflows/fleet-reliability-lab.yml   # path-filtered on fleet-reliability-lab/**
├── docs/runbooks/, docs/adr/, docs/postmortems/, docs/spikes/
├── contracts/schemas/, contracts/asyncapi.yaml
├── fleetsim/, ingest-bridge/, fleet-api/, state-writer/, chaosctl/, tools/openslo2pyrra/, tools/dlq-replay/
├── ros2/{src/ros2_mqtt_gateway, worlds, launch}
├── deploy/compose/, deploy/k3s/        # EdgeX Helm values, cluster-bridge overlay
├── observability/{otel,prometheus,alertmanager,grafana,slo/openslo,slo/pyrra}
├── tests/{unit,integration,e2e,perf,gameday,promtool,contracts}
└── evidence/                           # generated; CSV, exports, screenshots; committed per package rules
```

ADRs: EMQX BSL single-node; EdgeX over KubeEdge; OpenSLO as source of truth; Jazzy+Harmonic and the Lyrical+Jetty upgrade path.

## 17. Test plan and CI

| Layer | What | Where it runs |
|---|---|---|
| Unit | fleetsim state machine and network shim; schema encode/decode; `openslo2pyrra`; command idempotency; seq guards | every PR |
| Contract | JSON Schema + AsyncAPI fixtures in both directions; envelope examples | every PR |
| Integration (Compose: EMQX + bridge + NATS + state-writer + Postgres) | happy path, schema-invalid → DLQ, duplicate delivery, backpressure, command round-trip without Gazebo | every PR |
| EdgeX | S-E1–S-E3 against `make up-edge` | nightly / lab box |
| Promtool + oslo | generated burn-rate rules, OpenSLO validation | every PR |
| E2E sim-to-platform (required by the plan) | Gazebo robot → `ros2-mqtt-gateway` → EMQX → `ingest-bridge` → NATS → `state-writer` → Postgres → `GET /v1/devices/{id}/twin` shows pose and battery → `POST …/commands` `pause` → `cmd-ack` `completed` within 15 s | `make e2e-sim` on the lab box, nightly; **not** in PR CI (no Gazebo) |
| Perf | 200 devices × 1 Hz for 30 min; reconnect storm; p50/p95/p99 ingest freshness | lab box; numbers in TEST-REPORT.md |
| Chaos / game-day | §15 | scheduled lab run, evidence committed |

CI-green: path-filtered GitHub Actions for `fleet-reliability-lab/**` is green (unit, contract, integration, oslo, promtool, `go test -race`, image build). The e2e-sim job is required before merge of the WP5 completion PR but is recorded as a lab-box check, not a GitHub-hosted one. Evidence artefacts are produced by `make evidence` and linked from BUILD-REPORT / TEST-REPORT; they are not rewritten to hide failures.

## 18. Evidence and spikes

| Plan item | Artefact | Pass criterion |
|---|---|---|
| Fleet scale actually run | `evidence/budget/tier-2-*.csv`, `TEST-REPORT.md` | robot count, virtual device count, sustained msg/s, RSS vs 12 GiB gate — measured, not targeted |
| SLO definitions + burn-down | `observability/slo/openslo/*`, `evidence/<run>/pyrra/` | files validate; export from a real game-day window |
| Game-day timeline + PD incident ID | `evidence/<run>/timeline.jsonl`, `docs/postmortems/*` | IDs present **or** explicit `N/A — GATE G-2` |
| Failure-injection results | `evidence/<run>/` per FI | each injected FI has detect + abort + recovery times; misses logged |
| Honest negatives | BUILD-REPORT section | failures and skipped gates listed, not smoothed |
| CI green | Actions run + `make e2e-sim` log | §17 definition |
| E2E sim-to-platform | `tests/e2e` log | assertions in §17 hold |

| Spike | Question | Pass / fail |
|---|---|---|
| S-G1 | CpuLidar in apt or image? RTF / scan / RSS / render at 2 and 4 robots? | Versions ≥ 8.16.0/8.4.0 or source build; then §3.3 triggers decide Gazebo vs Webots |
| S-B1 | Does EMQX 6.3.3 boot without a licence file and hold 200 clients? | Yes, within 768 MiB, or fall back to 5.9.4 / Mosquitto |
| S-E1–E4 | EdgeX provision, rule syntax, command convergence, RSS | §4.3 |
| S-P1 | `pyrra generate` at 7d; CRD field names | Windows match §13; names documented |
| S-O1 | Events API v2 202 on the user's Free account | Gate G-2 |

## 19. Risks, gates and claim boundary

| ID | Risk | Mitigation / fallback |
|---|---|---|
| R1 | Gazebo RTF collapses on `llvmpipe` | CPU LiDAR if available; else Webots on T1–T4 |
| R2 | EMQX 6.3.3 licence/boot surprise | S-B1; 5.9.4 then Mosquitto |
| R3 | EdgeX integration stalls | S-E spikes; keep MQTT + Postgres twin; EdgeX becomes optional |
| R4 | 15 GB memory pressure | 12 GiB RSS gate; drop sim before raising limits |
| R5 | PagerDuty Free caps / missing account | G-2; `pd-sink`; IRM alternative; postmortems in-repo |
| R6 | WP4-GCP not opened | G-1; local NATS only; no GCP claim |
| R7 | Pyrra window rounding | Forbid ≤ 1d; confirm 7d with `pyrra generate` |
| R8 | Metric cardinality | `device_id` banned on metrics; collector drop |
| R9 | EdgeX 4.0 LTS window (end date **UNVERIFIED**, research estimated ~Mar 2027) | Pin 4.0.2; revisit at build if a 4.1 is current |
| R10 | Simulator realism over-claim | Physics-lite is labelled as such; never cited as robot performance |
| R11 | One-person incident command | Stated honestly in the game-day report |

Gates G-1 and G-2 are in §1.2. EdgeX go/no-go after S-E1/S-E2 is an internal gate, not a user one.

**Claim boundary.** Until WP5 ships with its BUILD-REPORT, the honest claim is: "designed a fleet-reliability lab; Gazebo/ROS 2 and EdgeX selected from a researched comparison." After it ships, claims are limited to artefacts in `evidence/` at a recorded SHA: lab-scale simulated fleet operations, error budgets and incident tooling exercised in game-days, and GCP services only once G-1 has a live result. Permitted wording: "lab run", "target", "measured on 8 vCPU / 15 GB / no GPU", "single-node". Prohibited: "production-grade", "production robotics fleet", "HA broker", "validated at scale" beyond the recorded device count. **Production robotics-fleet experience is never claimed.**

## Verification record (2026-12-06)

Checked by the orchestrator against upstream sources, not against model memory:

| Claim | Source |
|---|---|
| ROS 2 Jazzy May 2024–May 2029; Kilted May 2025–Nov 2026 | REP-2000 (`ros-infrastructure/rep`) |
| Gazebo Harmonic LTS EOL May 2029; Jetty LTS May 2031; Ionic EOL Dec 2026; Jazzy↔Harmonic recommended, Jazzy+Jetty incompatible; new-user rec is Lyrical+Jetty | gazebosim.org/docs/harmonic/releases and ros_installation |
| CpuLidar in gz-sensors 8.4.0 (2026-12-02) and gz-sim 8.16.0 (2026-12-03) | project changelogs and GitHub PR #725 / #4327. Apt presence was unverified on 2026-12-06 and is corrected below |
| EMQX BSL 1.1 from 5.9.0, single-node grant, no clustering; 6.3.3 / 5.9.4 / 5.8.9 tags | `emqx/emqx` LICENSE and Docker Hub |
| EdgeX edgex-go v4.0.2 (2026-05-29); images `*:4.0.2` on Docker Hub | GitHub releases + Docker Hub |
| KubeEdge v1.23.1 (2026-07-15) | GitHub releases |
| OpenSLO `openslo/v1`; `ratioMetric` good/bad+total | OpenSLO specification |
| Pyrra v0.10.2 (2026-09-18), `Windows()`, `ErrorBudgetBurn`, no OpenSLO ingestion; image `ghcr.io/pyrra-dev/pyrra:v0.10.2` HTTP 200 | `prometheus-community/pyrra` source; GHCR |
| PagerDuty Free limits; Events API v2; no PIR on Free | pagerduty.com/pricing and Events API v2 docs, fetched 2026-12-06 |
| Grafana OnCall OSS archived 2026-03-24 | GitHub API `archived=true` |
| Shared-services images and limits; loopback publishing; cluster-bridge | `platform-labs/shared-services/docker-compose.yml` |
| `nats:2.15.2-alpine` exists | Docker Hub |
| Grafana Cloud IRM free-tier user cap | Verified 2026-12-07: 3 active IRM users per month (grafana.com/pricing). The 2026-12-06 row had this as UNVERIFIED. |
| EdgeX 4.0 LTS end date | **UNVERIFIED** |

## Verification record (2026-12-07, build)

Checked while building `wp5-build`. These replace the unverified rows above.

| Claim | What was checked |
|---|---|
| OSRF Noble amd64 `libgz-sim8` 8.16.0-1~noble, plugins and cli the same, `libgz-sensors8` 8.4.0-1~noble | packages.osrfoundation.org stable Packages index, 2026-12-07. Jammy `libgz-sim8` was 8.15.0-1~jammy |
| ROS Jazzy vendor is gz-sim 8.15.0 and does not ship CpuLidar | `ros-jazzy-gz-sim-vendor` 0.0.13-1noble.20261031.125555 description: "Vendor package for: gz-sim8 8.15.0" |
| EMQX 6.3.3 file ACL strips `$share/{group}/` before the match | A subscribe to `$share/ingest/fleet/v1/+/+/telemetry` was checked as `fleet/v1/+/+/telemetry` (SUBACK reason 135 until the ACL used the stripped filter) |
| EMQX 6.3.3 boots without a licence file | Container log: community single-node licence. Image name is EMQX Enterprise 6.3.3. No HA claim |
| Pyrra 7d 1× short window is 1h30m | `pyrra generate` v0.10.2 on `device-freshness`, label `short: 1h30m`, `for: 45m0s` |
| oslo rejects good and bad together | oslo v0.13.0: "[bad, good] properties are mutually exclusive" |
| Grafana IRM free tier | grafana.com/pricing fetched 2026-12-07: "Limited to 3 active IRM users per month" |
| EdgeX 4.0 LTS end date | Still **UNVERIFIED** |
| Toxiproxy image | `ghcr.io/shopify/toxiproxy:2.13.0` started. `GET /version` returned `{"version":"2.13.0"}` |
| RTF and T1–T4 | 2 robots, OSRF gz-sim 8.16.0. Mean RTF 1.000 over 15 one-minute buckets. Triggers did not fire. 4 robots not run. Webots not started |
