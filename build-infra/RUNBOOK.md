# Build infrastructure runbook

Operations for the Bazel remote build cache (bazel-remote) and the Gazelle
drift check. Scope today: agent-control-plane (Go, `agent-control-plane/`).

Components:

| Piece | Where | Notes |
|---|---|---|
| bazel-remote v2.6.4 (HTTP :8080, gRPC :9092) | `build-infra/deploy/base/bazel-remote.yaml`, namespace `build-infra` | Argo CD app `build-infra` (ApplicationSet, target per cluster) |
| Blob store | MinIO bucket `bazel-remote-cache`, prefix `cache/` (shared-services) | Durable tier. Reached at 172.17.0.1:9000 (k3s-in-docker) or 10.42.0.1:9000 (k3s-host) |
| Local disk tier | `emptyDir` in the pod, `BAZEL_REMOTE_MAX_SIZE=16` GiB, LRU eviction | Wiped by a pod restart; refills from MinIO on demand |
| Client credential | Secret `bazel-remote-secrets`, key `client-authorization` | Never in git |
| Workspace | `agent-control-plane/.bazelrc`, `.bazelversion` | Config `--config=remote-cache` |

## 1. Use the cache from a developer machine

The cache is an accelerator. `bazel build //...` without `--config=remote-cache`
never touches it.

1. Forward the HTTP port of the cache (run it from a terminal and keep it open):

   ```bash
   export KUBECONFIG=~/.kube/platform-labs.yaml   # or the cluster's kubeconfig
   while true; do kubectl -n build-infra port-forward svc/bazel-remote 8080:8080; sleep 2; done
   ```

   `kubectl port-forward` drops connections under load, so the loop matters. In the
   build-infra verification, a single forward died mid-upload with
   `connection reset by peer`, and the build failed.

2. Write the local override (gitignored by `agent-control-plane/.gitignore`):

   ```bash
   cd agent-control-plane
   printf 'build --remote_header="Authorization=%s"\n' \
     "$(kubectl -n build-infra get secret bazel-remote-secrets -o jsonpath='{.data.client-authorization}' | base64 -d)" \
     > .bazelrc.user
   chmod 600 .bazelrc.user
   ```

3. Build with the cache: `bazel build --config=remote-cache //...`. Watch the summary
   line `INFO: N processes: X remote cache hit, ...`.

The HTTP endpoint (`http://127.0.0.1:8080`) is what `.bazelrc` uses. Do not switch it to
gRPC: on a gRPC cache outage Bazel stops at the capability query
(`Failed to query remote execution capabilities ... Connection refused`), while the
HTTP cache falls back (section 2).

## 2. Cache outage (fallback, drilled)

Symptoms: `WARNING: Remote Cache: Connection refused`, or a longer stall while
retries run (`--remote_timeout=10s`).

Expected behaviour: `--config=remote-cache` builds fall back to local execution
(`--incompatible_remote_local_fallback_for_remote_cache`). Plain builds never
depend on the cache.

What to do:

- Keep building. Either use it as is (slower, local) or drop the flag:
  `bazel build //...` is the local build.
- Fix the cache: `kubectl -n build-infra get pods,events`, then
  `kubectl -n build-infra logs deploy/bazel-remote`. Restart with
  `kubectl -n build-infra rollout restart deploy/bazel-remote`. A restarted pod
  starts with an empty disk tier and refills from MinIO.
- If MinIO is down, the pod logs an S3 error. Restore MinIO first (shared-services).

Drill record (2026-12-09, k3s-in-docker, `buchgr/bazel-remote-cache:v2.6.4`):

- The deployment was scaled to 0 with no pods. A fresh output base was built with
  `--config=remote-cache`. Result: exit 0, `WARNING: Remote Cache: Connection refused
  (connect failed): /127.0.0.1:8080`, and `INFO: 171 processes: 45 internal, 125
  linux-sandbox, 1 local`. The build completed locally.
- The same drill with the gRPC endpoint failed with exit 34. This is why the config
  uses HTTP.

## 3. Cache corruption recovery (procedure, not drilled)

Symptoms: Bazel errors that mention a blob or action result that cannot be read or
does not match its digest, after `remote cache hit` lines. Confirm with
`bazel build --config=remote-cache --noremote_accept_cached //...`. This re-executes
actions locally and still uploads the fresh results.

Recover in this order:

1. Find the bad object: the blob is `cache/cas.v2/<first 2 hex>/<sha256>` and action
   results are under `cache/ac.v2/`. Delete the object (MinIO console, or any S3
   client on bucket `bazel-remote-cache`).
2. Restart the pod (`rollout restart`) to drop the disk tier, which may hold the same
   bad entry.
3. Rebuild. Bazel re-uploads the verified results.

Full reset (only if the damage is widespread): delete every object under `cache/` in
the bucket, restart the pod, and accept one cold build. The cache is content-addressed,
so nothing is lost that cannot be rebuilt.

Rotate the client credential: delete the Secret `bazel-remote-secrets`, re-run
`infra/local/cluster.sh apply build-infra` (or the Ansible task with
`BUILD_INFRA_SECRETS_ENV_FILE`), then `rollout restart deploy/bazel-remote`. Every
developer then regenerates `.bazelrc.user`.

## 4. Eviction and retention

- Local disk tier: bazel-remote keeps at most `BAZEL_REMOTE_MAX_SIZE` GiB (16) and
  evicts least-recently-used entries. The emptyDir `sizeLimit` (20Gi) sits above that.
- MinIO objects: the configured eviction applies to the local tier only. No
  lifecycle rule exists on the bucket yet. **Open item:** add a MinIO expiration rule
  on prefix `cache/` (for example, 30 days), so the bucket does not grow without
  limit. Check its size with the MinIO console or a S3 client.

## 5. Gazelle drift fix

CI job `gazelle-drift` runs `bazel run //:gazelle -- -mode=diff` and fails when a
BUILD file does not match `go.mod` and the sources. The failure prints the diff.

Fix:

```bash
cd agent-control-plane
bazel run //:gazelle            # rewrite the BUILD files
bazel run //:gazelle -- -mode=diff   # exit 0 when clean
git add -A && git commit        # commit the regenerated BUILD files with the Go change
```

Demonstration (2026-12-09): removing `//internal/metrics` from
`cmd/control-plane/BUILD.bazel` made `-mode=diff` exit 1, with the diff
`+        "//internal/metrics",`. Restoring the file made it exit 0.

Attributes Gazelle does not generate are kept. `internal/itest/BUILD.bazel` carries
`tags = ["integration"]` this way.

## 6. Ownership and locations

- Manifests: `build-infra/deploy/` (base, targets `k3s-in-docker` and `k3s-host`).
- Argo CD: `infra/argocd/build-infra-root.yaml` and `infra/argocd/build-infra/`.
- Bootstrap: `infra/local/cluster.sh` (`apply_root build-infra`) and
  `infra/ansible/tasks/sideprojects.yml` (secret from `BUILD_INFRA_SECRETS_ENV_FILE`).
- Reproducibility record: `build-infra/REPRODUCIBILITY.md`.
- Acceptance evidence: `agent-control-plane/BUILD-REPORT.md`.
