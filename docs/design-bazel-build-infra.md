# Design — Bazel Build Infrastructure (Hermetic Builds, Remote Cache)

Status: DRAFT, 2026-12-07.
Repo home: agent-governance (the build target), with the cache infrastructure in platform-labs `build-infra/`. One repo is Bazel-ified first; the pattern is proven there before it is offered to any other repo.

## Goal

Give one real repository hermetic, reproducible builds with Bazel, a remote build cache, and an artifact registry — so that "large-scale build infrastructure" is demonstrated on a real codebase with measured cache-hit rates and byte-identical rebuilds, not on a hello-world repo.

## Gap coverage

| Theme | Job | Gap (JD wording, condensed) | Component that covers it |
|---|---|---|---|
| Large-scale build infrastructure / Bazel (partial) | Grafana Labs 369639 | Large-scale build infrastructure, Bazel named in the JD | The whole add-on (§1–§4) |
| CI/CD pipeline standards, guardrails, quality gates (partial, supporting) | Branch 337881 | Reproducible, gated build pipeline | §4 CI migration of the Go build path with Bazel verification |

## Architecture

- **Scope decision (the important one): Go services in agent-governance first.** The governance product's Go code (control plane, endpoint agent, the Wire DI device-registry service) is the Bazel target. The TypeScript console is explicitly phase 2 (rules_js/aspect is a second, larger migration) and Rust is out of scope entirely. Scoping to Go keeps the migration shippable: one language, one ruleset, one proof. The design records this scope decision and its reason, so a reviewer does not mistake a Go-only Bazel build for a whole-repo one.
- **Ruleset: rules_go + Gazelle.** `rules_go` for Go builds, Gazelle for BUILD-file generation (run in CI in check mode so a drifted BUILD file fails the build). Go toolchain pinned and hermetic (Bazel downloads a fixed Go version; the host Go toolchain is never used). `go.mod` remains the source of truth for dependencies; Gazelle generates from it.
- **Remote cache: bazel-remote backed by MinIO.** The cache is `bazel-remote` (open-source, single binary) storing CAS blobs in the shared-services MinIO (S3-compatible) — no new storage system, no vendor cache service, no BuildBuddy cloud. Cache scope is build outputs only (remote execution is out of scope, see below). The cache runs as a container in the shared-services estate with its own Argo CD application; cache size limits and eviction policy are configured in-repo. Authentication to the cache is by a shared token from the secret path; CI and local developers use the same cache endpoint.
- **Artifact registry: GHCR (existing).** Bazel-built images are pushed to GHCR through the existing GitHub Actions path; Bazel does not introduce a second registry. The image build uses `rules_oci` (no Docker daemon in the build — hermetic image assembly from the Bazel-built binaries), which is itself part of the hermetic story.
- **Reproducibility, the actual proof.** The build must be reproducible: two clean builds on different machines (CI + one developer machine, or two CI runs with a cleared local cache) produce byte-identical binaries, verified by SHA-256 comparison and recorded in the report. Non-reproducible inputs (timestamps, build paths, random seeds) are eliminated by Bazel's stamping controls and by rule — the report names any input that could not be made deterministic and what was done about it.
- **CI migration.** The Go build/test jobs in the repo's GitHub Actions migrate to Bazel (`bazel build //...`, `bazel test //...`) with the remote cache enabled; the non-Go jobs (console, lint, security scan) stay on their existing runners. The migration is one commit per job, each green before the next, and the old `go build` path is removed only after Bazel has been green for a full release cycle — the design does not allow a flag-day migration.
- **Local developer experience.** `bazel build //...` and `bazel test //...` are documented in the repo README with the cache configuration; a developer with no cache access can still build (cache is an accelerator, not a requirement). Gazelle regeneration is a documented one-command step.

## Build order

1. `MODULE.bazel`/`WORKSPACE` + Gazelle bootstrap for the Go packages; `bazel build //...` green locally with no remote cache.
2. `bazel-remote` on MinIO in the shared estate; CI wired to the cache; first cache-hit-rate measurement.
3. `rules_oci` image builds; one service's image built by Bazel and deployed through the existing Argo CD path (proving the Bazel image is the deployed artifact, not a side artifact).
4. Reproducibility proof: two clean builds, SHA-256 comparison, report.
5. CI migration of the Go jobs, one job at a time; old `go build` path removed after a full green release cycle.
6. Documentation: build guide in the repo README, cache operations in the runbook.

## Deliverables

- `MODULE.bazel`/`WORKSPACE`, generated `BUILD` files, `.bazelrc` (cache endpoint, hermetic flags).
- `build-infra/` — bazel-remote deployment (Argo CD app), cache config, eviction policy.
- Reproducibility report (two clean builds, hashes compared) and cache-hit-rate report (measured over at least one week of CI).
- `build-infra/RUNBOOK.md` — cache outage (builds fall back to local, documented and tested), cache corruption recovery, Gazelle drift fix.
- BUILD-REPORT with the evidence.

## Acceptance criteria (all must be evidenced)

- `bazel build //...` and `bazel test //...` are green for the Go packages, in CI and locally.
- Remote cache hit rate is measured and reported over at least one week of CI (target: a majority of actions cached on a no-change rebuild; report the actual rate, not the target).
- Two clean builds produce byte-identical binaries (SHA-256 match), recorded in the reproducibility report.
- One service's deployed image is the Bazel-built `rules_oci` image, verified by image digest in the deployment record.
- A cache-outage drill is run: with bazel-remote down, CI still builds (slower, locally) and the fallback is recorded.
- Gazelle drift fails CI (demonstrated by one intentionally stale BUILD file, then fixed).

## CV framing (draft, finalize only from measured results)

"Bazel build infrastructure (side project) — hermetic Go builds with rules_go and Gazelle, a self-hosted remote build cache (bazel-remote on object storage), reproducible byte-identical builds verified by hash, and OCI image builds without a Docker daemon."

Rules: no "POC" wording in any user-visible name or doc title inside the project; side-project labeling stays honest; the builder reports final results only, with the evidence above.

## What this deliberately does NOT cover

- Remote execution (RBE) — cache only. Remote execution is a second project (worker fleet, scheduling, sandboxing) and is not smuggled in here.
- The TypeScript console (phase 2), Rust, or any other language — Go only, by the scope decision above.
- A second artifact registry — GHCR stays the registry.
- BuildBuddy cloud or any vendor build service — the cache is self-hosted, open-source.
- Replacing GitHub Actions — Bazel is the build tool inside the existing CI, not a new CI system.
