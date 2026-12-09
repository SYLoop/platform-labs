# Bazel build infrastructure: build report

Branch `claude/bazel-build-infra`. Measured 2026-12-09 on the verification
host. All numbers are from the command output named under "Evidence".

## Scope

- Design target was `agent-governance`. This session can reach only
  `SYProds/platform-labs`, so the design was applied to the Go code in
  `agent-control-plane/` (its own `go.mod`). Go only. TypeScript and Rust are out
  of scope, as in the design.
- The Bazel workspace is `agent-control-plane/` (`MODULE.bazel`, `.bazelversion`,
  `.bazelrc`). The repo root is not a Bazel workspace, so the existing
  `agent-control-plane.yml` go build and test CI is unchanged.
- Bazel 9.3.3 through bazelisk. Go SDK 1.27.3, pinned by checksum. The host Go is
  1.24.7 and is never used.

## Acceptance criteria

Status: MET, PARTIAL, or NOT MET. "NOT MET" lists the blocker.

| # | Criterion | Status | Evidence |
|---|---|---|---|
| 1 | `bazel build //...` green (locally) | MET | E1 |
| 2 | `bazel test //...` green (locally) | MET (unit tests). Integration tests excluded by design, see E2 | E2 |
| 3 | `bazel build //...` and `bazel test //...` green in CI | PENDING: the PR CI run is reported with the PR | `.github/workflows/bazel.yml` |
| 4 | Gazelle drift check in CI | MET (job added and demonstrated locally to fail on a stale BUILD file and pass after the fix) | E4 |
| 5 | Two clean builds, identical SHA-256 of the binaries | MET (same machine, different output bases and source paths). Cross-machine comparison NOT DONE | E5, `build-infra/REPRODUCIBILITY.md` |
| 6 | Image built by rules_oci, base pinned by digest | MET | E6 |
| 7 | One service's deployed image is the Bazel image, verified by digest in the deployment record | NOT MET: the Bazel image is built and loaded locally but not pushed to GHCR, and no Argo CD deployment uses it. Blocker: the GHCR push and the image tag bump go through the existing CI build job, which this change does not touch. The digest is recorded (E5) | E5, E6 |
| 8 | Remote cache hit rate, no-change rebuild | MET (local, one run): 124 of 171 processes (72.5%) were remote cache hits. 124 of the 126 remote-eligible spawns (98.4%). Summary line in E7 | E7 |
| 9 | Remote cache hit rate, one week of CI | NOT MET: one week of CI cannot have passed yet. Blocker: time. The CI job uses no remote cache (no secret), so CI does not contribute to this metric | E7 |
| 10 | Cache outage drill: CI or the local build still succeeds | MET for local builds: with bazel-remote scaled to 0, `--config=remote-cache` completed locally (exit 0). With the gRPC endpoint it failed (exit 34). The config now uses HTTP. CI does not use the cache, so CI is unaffected by design | E8 |
| 11 | bazel-remote deployed with max size, eviction, S3 backend, token auth | MET (deployed by Argo CD on local k3s, Synced/Healthy). Eviction configured (16 GiB) but not exercised. Token auth verified (anonymous 401, client token 200) | E9 |
| 12 | Gazelle, cache, and runbook docs | MET: `build-infra/RUNBOOK.md`, `build-infra/REPRODUCIBILITY.md` | repo |

## Integration tests

`internal/itest` (6 files) needs PostgreSQL and Redis (`ACP_TEST_ADMIN_DATABASE_URL`,
`ACP_TEST_REDIS_URL`). It is tagged `integration`. `.bazelrc` excludes that tag from
`bazel test`, and `bazel test --config=integration` runs it. It was NOT run in this
change. Reason: running it here would create roles and databases on the shared
PostgreSQL. CI runs it in the existing Go workflow with service containers.

## Evidence

**E1. Build.** `bazel build //...` (fresh, first run):
`INFO: Found 27 targets...`, `INFO: 218 processes: 59 internal, 159 linux-sandbox`,
`INFO: Build completed successfully, 218 total actions`.
The final tree (after the last changes) gives `INFO: Found 31 targets` with
`Build completed successfully`.

**E2. Test.** `bazel test --nocache_test_results //...`:

```
//internal/auth:auth_test                 PASSED in 0.1s
//internal/governance:governance_test     PASSED in 0.1s
//internal/ingest:ingest_test             PASSED in 1.4s
//internal/protocol:protocol_test         PASSED in 0.1s
Executed 4 out of 4 tests: 4 tests pass.
```

`bazel query 'kind(go_test, //...)'` lists five go_test targets, the fifth being
`//internal/itest:itest_test`. `bazel query 'attr(tags, integration, //...)'` returns
only `//internal/itest:itest_test`.

**E3. Hermetic toolchain.** The Go stdlib and compiler are built from
`external/rules_go++go_sdk+go_sdk` (the `GoStdlib` action in the build log). Bazel ran
with PATH limited to `/usr/bin:/bin` and the bazelisk binary, with no Go on PATH.

**E4. Gazelle drift.**
- Clean tree: `bazel run //:gazelle -- -mode=diff` exits 0.
- Stale BUILD file: removing `"//internal/metrics"` from
  `cmd/control-plane/BUILD.bazel` makes the same command exit 1, with the diff
  `+        "//internal/metrics",`.
- `git checkout` restores the file, and the command exits 0 again.
- CI job `gazelle-drift` in `.github/workflows/bazel.yml` runs this command.

**E5. Reproducibility.** Three clean builds: A (worktree, `ob-A`), B (a copy at a
different path, `ob-B`), and F (final tree, `ob-F`). Hashes:

```
control-plane  c64ab5084f2c40a25a999f86709257d629b49602924123dcd7d03fe621d638df   (A, B, F)
agent-sim      76a7b986aa9aa83f361495c8bbda7484d217b26ffbe7834d0c8cfa28819bc4a1   (A, B, F)
image manifest sha256:8715048ea2763523b0725ee2f3cd3157986b191f1af07b06fa1b7054015f8851 (A, B, F)
```

Full record: `build-infra/REPRODUCIBILITY.md`.

**E6. Image.** `bazel run //:image_tarball` loads
`ghcr.io/syprods/agent-control-plane:bazel` (`Loaded image: ...`). Config: user
`65532:65532`, entrypoint `/usr/local/bin/control-plane`, cmd `serve`, base
`gcr.io/distroless/static-debian12` by digest. Smoke checks, as in the Dockerfile
CI job: `migrate` without a DSN prints `ACP_OWNER_DATABASE_URL` (1 match),
`agent-sim -h` prints `gateways` (1 match), and the read-only root filesystem works.

**E7. Cache, no-change rebuild.** Populate: a fresh output base with
`--config=remote-cache` uploaded the outputs. MinIO then held 1047 objects, 114.7 MB.
Rebuild in another fresh output base, same targets, HTTP endpoint:

```
INFO: 171 processes: 124 remote cache hit, 45 internal, 2 linux-sandbox.
INFO: Build completed successfully, 171 total actions
```

124 / 171 = 72.5% of processes. The 45 "internal" are Bazel-internal actions and are
not cacheable. Of the 126 remote-eligible spawns, 124 were hits (98.4%). The two
local spawns are not named in the summary, so their cause is not recorded.

An earlier gRPC rebuild in another output base reported `123 remote cache hit`
(`INFO: 171 processes: 123 remote cache hit, 45 internal, 3 linux-sandbox.`), but its
first attempt failed because the gRPC port-forward dropped mid-download.

**E8. Outage drill.** bazel-remote scaled to 0 pods, port-forward stopped. Fresh output
base, `bazel build --config=remote-cache //cmd/control-plane:control-plane
//cmd/agent-sim:agent-sim //:image`:

```
WARNING: Remote Cache: Connection refused (connect failed): /127.0.0.1:8080
INFO: 171 processes: 45 internal, 125 linux-sandbox, 1 local.
INFO: Build completed successfully, 171 total actions
```

Exit 0. The same drill with the gRPC endpoint: `Failed to query remote execution
capabilities: ... Connection refused`, exit 34. That is why the config uses HTTP.
Cache-only fallback needs `--incompatible_remote_local_fallback_for_remote_cache`
(set in `.bazelrc`).

**E9. Deployment (local k3s, `k3s-in-docker`).** Argo CD Application `build-infra`:
`Synced`, `Healthy`, revision `d0a2bb3`. Pod `bazel-remote` 1/1 Running. Startup log:
`Will evict at max size: 16.00 GB`, `Authentication: basic`. Auth check: anonymous
`GET /status` returns 401, the client token returns 200, and a CAS PUT with the client
token returns 200 (in-cluster). The PUT and GET round trip, and the object landing in
MinIO under `smoke/cas.v2/`, were tested in a local Docker smoke run with the same
image and settings. That smoke run's objects were deleted afterwards.

## Decisions and deviations

- **Module versions.** rules_go 0.65.0, gazelle 0.54.0, rules_oci 2.3.5, rules_pkg
  1.4.0.
- **GitHub archive blocked in the sandbox.** aspect_bazel_lib 2.21.1 and bazel_lib
  3.0.0 (both pulled in through rules_oci) register a bats test toolchain whose sources
  come from GitHub archives (bats-core, bats-support, bats-assert, bats-file). This
  proxy returns 403 for them, and no target here uses bats. The fix is a committed patch
  per module (`patches/*-no-bats.patch`, applied with `single_version_override`) that
  removes only the bats registration. CI gets the same graph.
- **Cache endpoint.** The config uses HTTP (`:8080`), not gRPC (`:9092`), because of the
  outage behaviour in E8.
- **Disk tier.** `emptyDir`, not a PVC. With local-path (`WaitForFirstConsumer`), Argo CD
  waits for a PVC that only binds when a pod exists, and the sync never reached the
  Deployment (observed, fixed in `d0a2bb3`). MinIO is the durable tier.
- **Auth.** htpasswd `{SHA}` entry, made with openssl only. The token is 192 bits random,
  so an unsalted digest is not guessable. bcrypt was verified too, but the cluster
  bootstrap has no bcrypt tool.
- **Attribution.** The brief names "Claude Opus 5.5". The session's system reminder
  (which replaces earlier guidance) names "Claude Haiku 5.5". The commits use Haiku.

## Open items

1. One-week CI cache hit rate: NOT MET (time).
2. Bazel image deployed through Argo CD (GHCR push and tag bump): NOT MET (needs a CI
   push path outside this change).
3. Cross-machine reproducibility (CI and a developer machine): not compared.
4. Bucket lifecycle rule on `cache/` (retention): not set. See RUNBOOK section 4.
5. bazel-remote uses the MinIO root credentials. A scoped MinIO service account is the
   follow-up.
6. TLS for bazel-remote is not enabled. Traffic goes over plain HTTP on the cluster
   bridge. Enable TLS (`BAZEL_REMOTE_TLS_*`) before any exposure beyond localhost.
7. Eviction under load not exercised.
8. In-cluster state after merge. For testing, the local k3s Argo CD application
   `build-infra` and its ApplicationSet point at `claude/bazel-build-infra` (in-cluster
   only, not committed). After the merge, reset them:
   `kubectl -n argocd patch applicationset build-infra --type merge -p '{"spec":{"template":{"spec":{"source":{"targetRevision":"main"}}}}}'`,
   and restore `automated` sync on the ApplicationSet template. The root
   `build-infra-root` was set to the branch too, so reset it to `main` as well.
9. Bucket `bazel-remote-cache` was created by hand on the shared MinIO (boto3), not
   by a script.
