# S-E1 to S-E4: EdgeX Foundry 4.0.2

Run on 2026-12-07. k3s is not installed and this VM has no systemd, so `deploy/k3s/edgex-values.yaml` was not applied. The stack is the official `docker-compose-no-secty.yml` from tag v4.0.2. Mosquitto's host port is 1885, so it does not take EMQX's 1883. Postgres is on host port 5433.

Compose containers could not dial each other until the legacy iptables FORWARD chain accepted the compose bridge. After that, core-metadata `GET /api/v3/ping` returned 200.

| Spike | Result |
|---|---|
| S-E1 | 200 devices `vdev-001`..`vdev-200`, profile `virtual-robot`. List p99 **0.003 s** over 30 calls (pass line is under 2 s). Metadata totalCount 210, which includes 10 example devices. One core-data event for `vdev-001` shows `battery`, `position`, `motor_temp`, and `error_flags`. |
| S-E2 | The design FOREACH with `{resource, value}` objects is a 400 lex error on `{`. A FOREACH over a four-element value list is accepted and republished 4 payloads from one message. `tokens(topic, "/")` inside FOREACH threw because `topic` was undefined. `device-mqtt` was not started. The four named core-data resources were posted to the core-data event route (HTTP 201). |
| S-E3 | `pause`, `reroute`, and `config_push` returned 404 `DeviceResource not found`. `WriteInt8Value` on `Random-Integer-Device` returned 200 in about 2 ms. `desired_version` was not observed. |
| S-E4 | Sum of container RSS **181 MiB**. The §10 edgex-core limit is 1280 MiB. |

The EdgeX 4.0 LTS end date is still unverified. Detail is in `evidence/edgex-spike.json`.
