# Progressive Delivery Platform verification (local k3s, 2026-11-29 UTC)

Raw, unedited command output captured while verifying Progressive Delivery Platform on a
throwaway single-node k3s v1.37.2 (in Docker, `infra/local/cluster.sh`)
with Argo CD v3.6.3, Argo Rollouts v1.10.2 (chart 2.43.12) and
Prometheus v3.16.0 (chart 31.0.0) — all add-ons and the workload synced
by Argo CD from this repository. Images were built locally from the
commit named in each tag and imported into the cluster's containerd.
The cluster was deleted afterwards.

| File | What it shows | Commits |
|---|---|---|
| `01-canary-advance.txt` | release 1.1.0 -> 1.2.0: Rollout steps 1/5 (20%) -> 3/5 (50%) -> 5/5 (100%), mixed responses during the 50% step, background AnalysisRun 7/7 Successful (success rate 1) | `e4e6b4e`, `d1f1332` |
| `02-flag-flip.txt` | `new-behavior` off -> on by a git commit to `deploy/k8s/flags/flags.json`: flagd pod rolled (hashed ConfigMap), progressive-delivery-platform ReplicaSet unchanged, `/behavior` response changes | `ab4d1d7` |
| `02a-flag-flip-first-attempt-stale-cache.txt` | first flip attempt: the provider's client cache kept serving the old value after flagd restarted. Fixed in 1.2.1 (`WithoutCache`), flag reset and flipped again (02) | `b0fc3e0`, `eb46fc6`, `0e97f57` |
| `03-auto-rollback.txt` | deliberately broken release 1.3.0 (`/behavior` -> 500): canary at 20%, analysis Failed (2 > failureLimit 1), RolloutAborted, canary scaled to 0, stable 1.2.1 serving; Prometheus shows the canary hash served only 500s | `492227c`, `2db6699` |
| `03b-auto-rollback-retry-and-restore.txt` | same bad release retried after the query change in `91f5e0e` (all-5xx canary measured as `[0]` instead of `[]`): aborted again; then `git revert` + pin to the last good image -> Rollout Healthy, all Applications Synced/Healthy | `91f5e0e`, `df41441`, `52f9068` |
| `04-resource-usage.txt` | `kubectl top` of the Progressive Delivery Platform components at the end | |

Timestamps in the files are UTC.
