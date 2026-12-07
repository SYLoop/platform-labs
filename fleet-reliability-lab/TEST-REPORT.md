# TEST-REPORT

Measured on this lab VM on 2026-12-07. The host is 4 vCPU, 15 GiB, no swap, no GPU. These numbers are lab measurements. They are not a production robotics result.

## Unit and contract

`go test -race ./...` passes for fleetsim, ingest-bridge, contract, fleetstore, fleet-api, state-writer, pd-sink, chaosctl, openslo2pyrra, and dlq-replay. The ROS mapper tests pass and do not import rclpy. They cover the pose-text parser and the command-ack object.

`oslo validate` (v0.13.0) accepts the four OpenSLO files. `promtool` 3.13.6 `check rules` accepts the generated rules. `promtool test rules tests/promtool/freshness_burn.test.yml` passes: at 20 minutes a 20% stale ratio fires the 7d `ErrorBudgetBurn` alerts for 14× critical (`short=1m`, `long=15m`), 7× critical (`short=8m`, `long=1h30m`), and 2× warning (`short=30m`, `long=6h`).

## MQTT to NATS

`go test -tags integration ./tests/integration` starts EMQX 6.3.3 and NATS 2.15.2.

- Subject `fleet.v1.telemetry.lab.vdev-001`
- Latency **748.716µs** (one message, localhost). The SLO target is 2 s.
- A second publish with the same seq produced no second NATS message within 500 ms.
- A `{` payload was delivered to `fleet.v1.dlq.bridge`.

Recorded in `evidence/mqtt-nats-latency.json`.

## S-B1: 200 devices for 30 minutes

`evidence/soak-200-30m.json`. One fleetsim process, profile `lan-good`, fresh JetStream streams (every stream was 0 before the run), monotonic seq per device. Wall clock 1803.3 s.

| Count | Value |
|---|---:|
| Ingest accepted | 372000 |
| Duplicate | 0 |
| Dropped | 0 |
| Invalid or error | 0 |
| `FLEET_TS` telemetry | 359800 (1799 per device) |
| `FLEET_STATE` state and status | 12200 |
| Accepted minus JetStream | 0 |

Ingest rate 206.29 messages/s. Telemetry rate 199.52 messages/s.

Freshness histogram (`fleetlab_ingest_freshness_seconds`): mean **0.170 s**. The 0.50 quantile sits in the 0.25 s bucket (upper bound 0.25 s). The 0.95 quantile sits in the 0.5 s bucket. The 0.99 quantile sits in the 1 s bucket. 371915 of 372000 samples are in the 2 s bucket or below.

fleetsim max RSS **128372 KiB**. EMQX peak sample **380.8 MiB / 768 MiB** at **48.64%** CPU, last sample 333.7 MiB. NATS peak sample 91.7 MiB / 384 MiB.

The fleetsim counter's last scrape is 366400, which is 5600 below ingest. That scrape is the last one while the process was still up, about half a minute before exit, so it misses 5400 telemetry publishes and the 200 shutdown status messages. Those 5600 are in the accepted count and in JetStream. The 2-minute dedupe window did not remove any of them.

An earlier 12 s run of 200 devices is in `evidence/perf-short-run.json`. It reused device ids inside the dedupe window and is not this soak.

## Gazebo

Image `fleetlab-gz:8.16.0`. Packages recorded in the image:

- `gz-harmonic` 1.0.0-1~noble
- `gz-sim8-cli` 8.16.0-1~noble
- `libgz-sim8` 8.16.0-1~noble
- `libgz-sim8-plugins` 8.16.0-1~noble
- `libgz-sensors8` 8.4.0-1~noble

ROS 2 Jazzy is not in the image. The Jazzy vendor package is gz-sim 8.15.0 and has no CpuLidar plugin. `libgz-sim-cpu-lidar-system.so` and `libgz-sim-imu-system.so` are in this image. The world is `ros2/worlds/lab_2robots.sdf`. Both robots published lidar and IMU. `evidence/gazebo-rtf.json`.

Real-time factor is sim time divided by wall time, one-minute buckets, 21:42:36Z to 21:58:15Z, while the 200-device soak was also running:

| | RTF |
|---|---:|
| Mean of 15 buckets | 0.999976 |
| Minimum bucket | 0.998255 |
| Maximum bucket | 1.001371 |
| Cumulative `real_time_factor` at the end | 0.998762 |

The container stayed near **68 MiB** and about 10% of one CPU. No OOM. No swap on the host.

The robot_01 lidar topic delivered **199 frames in 20 s (9.95 Hz)**. The sensor update rate is 10 Hz. There is no ROS `/scan` topic in this image, so T2's `/scan` mean was not measured. The Gazebo lidar topic did not starve.

Five clean restarts each reached the lidar and IMU topics in 3.3 s. None exited and none was OOM-killed.

| Trigger | Result |
|---|---|
| T1, 2 robots, mean RTF under 0.85 | Not fired. Mean 1.000. The 4-robot case was not run. |
| T2, `/scan` under 8 Hz | ROS `/scan` was not measured. The gz lidar topic was 9.95 Hz. |
| T3, RSS over 12.5 GB, or OOM, or swap | Not fired. Sim RSS about 68 MiB. Nav2 was not started. |
| T4, crash or hang in at least 2 of 5 starts | Not fired. 5 of 5 starts published sensors. |

Webots was not started.

The gateway ran on the host because this VM's legacy iptables FORWARD policy dropped traffic between containers. It read pose text with `docker exec gz topic` and published `telemetry-v1` for `sim-robot-01` and `sim-robot-02`. Battery is the fixed lab value 90% / 24.1 V. The robots are not driven. A `pause` command is acked `completed` by the gateway. That is the contract status, not a Nav2 result.

## e2e sim path

`make e2e-sim` is `go run ./tests/e2e`. It ran once against the live broker. `evidence/e2e-sim.json`.

- Both sim devices arrived on NATS and were applied by `state-writer`.
- `GET /v1/devices/sim-robot-01/twin` returned class `sim`, position x = -2, battery 90% / 24.1 V.
- `POST /v1/devices/sim-robot-01/commands` with `pause` was accepted.
- `command-ack-v1` status `completed` was on NATS **1.094 ms** later. `FLEET_CMD` and `FLEET_CMDACK` each gained one message.

Postgres is not on this path. The running `ingest-bridge` is uplink only, so the e2e process republished the NATS command onto MQTT as the `ingest-bridge` user. The design's 15 s ack bound was met on localhost.

## EdgeX 4.0.2

k3s is not installed and this VM has no systemd, so the chart was not applied. Compose is the file `docker-compose-no-secty.yml` from tag v4.0.2. Host port 1883 was published as 1885 so it did not take EMQX's port. Postgres was published as 5433. `evidence/edgex-spike.json`.

The stack did not become ready until legacy iptables accepted the compose bridge. After that, `GET /api/v3/ping` on core-metadata returned 200.

| Spike | Result |
|---|---|
| S-E1 | **200** devices named `vdev-001` through `vdev-200` on profile `virtual-robot`. Metadata `totalCount` 210, including 10 example devices from the compose file. 30 list calls: p50 **0.0022 s**, p99 **0.003 s**, max 0.003 s. The pass line is p99 under 2 s. One event for `vdev-001` is visible in core-data with resources `battery`, `position`, `motor_temp`, and `error_flags`. |
| S-E2 | The design FOREACH that uses `{resource, value}` objects returns **400**, `lex_error`, illegal `{`. `FOREACH [payload.battery.pct, payload.position, payload.motor_temp_c, payload.error_flags]` is accepted. One message matched, and the republish action succeeded **4** times, with payloads `90.0`, `{"x":-2}`, `[31.2]`, and `["obstacle_stuck"]`. `tokens(topic, "/")` inside that FOREACH threw `badarg` because `topic` was undefined, so the design's device-id expression did not run. `device-mqtt` was not in this compose. The four named core-data resources came from `POST /api/v3/event/.../battery`, which returned 201. |
| S-E3 | `pause`, `reroute`, and `config_push` on `vdev-001` each returned **404** `DeviceResource not found`. `PUT .../Random-Integer-Device/WriteInt8Value` returned **200** in 1.8–2.0 ms. `desired_version` was not observed. The lab twin is not written from EdgeX. |
| S-E4 | Sum of EdgeX container RSS **181 MiB**. The §10 `edgex-core` limit is 1280 MiB. The 12 GiB host gate was not close. |

The EdgeX 4.0 LTS end date is still unverified.

## Live Prometheus burn

Prometheus 3.13.6 on 127.0.0.1:9090, rules from `device-freshness.yaml`, scrape and evaluation every 15 s. A local process added 80 fresh and 20 stale observations every 15 s. `evidence/burn-live.json`.

The series starts at 21:32:41Z. Rules were not loaded until 21:43:35Z because the first config named a rule path that does not exist on this host. The TSDB kept the scrapes. After reload the burn rates were 0.20. The 14× threshold is 0.14.

| Alert | State at 22:12Z |
|---|---|
| 14× critical, short 1m, long 15m, `for` 1m | **firing** since 21:43:51Z (pending then; firing observed at 21:46Z). Still firing after the 15-minute lookback was full (21:47:41Z). |
| 7× critical, short 8m, long 1h30m, `for` 4m | **firing**. The 1h30m lookback is not 90 minutes of samples. `rate()` on the samples present was 0.20. |
| 2× warning, short 30m, long 6h, `for` 15m | **firing**. The 6h lookback is not six hours of samples. |
| 1× warning, short 1h30m, long 1d, `for` 45m | **pending**. The `for` duration had not elapsed. |

`SLOMetricAbsent` was inactive.

## OTel and Toxiproxy

`evidence/otel-toxi.json`.

- `otel/opentelemetry-collector-contrib:0.136.0` logged `Everything is ready` at 21:33:31Z. The Tempo exporter warns that `tempo:4317` does not resolve. The process stayed up.
- `POST` to `:4318/v1/metrics` returned 200. The prometheus exporter on `:8889` showed `fleetlab_otel_smoke_total` with job `fleetlab/fleetlab-smoke` and no `device_id` or `fleet.device_id` label.
- `ghcr.io/shopify/toxiproxy:2.13.0` answered `GET /version` with `{"version":"2.13.0"}`.

## Gates

G-1 and G-2 were not opened. No cloud credentials were used. `pd-sink` was not pointed at PagerDuty.
