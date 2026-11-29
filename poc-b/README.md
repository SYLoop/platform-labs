# POC-B — Progressive delivery

Canary releases with **Argo Rollouts**, server-side feature flags with
**OpenFeature + flagd**, and **automatic rollback** when the canary's
Prometheus metrics go bad — layered on the same GitOps flow as POC-A
(GitHub Actions -> GHCR -> kustomize tag bump -> Argo CD).

Personal side project; verified on a throwaway local k3s cluster
(see `docs/`).

## What's here

```
poc-b/
├── app/              Go HTTP service (OpenFeature flagd provider, Prometheus metrics)
├── Dockerfile        static binary on distroless/static:nonroot (~8 MB)
├── ci/               build-poc-b.yml, the CI workflow (to move into .github/workflows/)
├── deploy/k8s/       Kustomize manifests Argo CD syncs
│   ├── rollout.yaml            Rollout: 20% -> 50% -> 100% with pauses, background analysis
│   ├── analysis-template.yaml  Prometheus success-rate gate (canary pods only)
│   ├── services.yaml           poc-b / poc-b-stable / poc-b-canary
│   ├── flagd.yaml              flagd Deployment + Service
│   ├── flags/flags.json        flag definitions (the "new-behavior" flag)
│   └── loadgen.yaml            synthetic traffic so the gate has data
└── docs/             raw proof output from the local verification
```

Cluster add-ons are Argo CD Applications in `infra/argocd/poc-b/`
(app-of-apps root: `infra/argocd/poc-b-root.yaml`): the Argo Rollouts
controller and a lean Prometheus (server only, 10s scrapes, 6h
in-memory retention, resource limits set), both from pinned upstream
Helm charts.

## Service

| Endpoint | Purpose |
|---|---|
| `GET /healthz` | liveness/readiness, reports release + build version |
| `GET /behavior` | business endpoint; response depends on release and the `new-behavior` flag |
| `GET /metrics` | Prometheus metrics: `http_requests_total{handler,code}` |

Flags are evaluated through the OpenFeature Go SDK with the flagd
provider (gRPC to the `flagd` Service). If flagd is unreachable the
service keeps serving with code defaults and reconnects in the
background. The provider's client-side cache is off: verification
showed a cached value surviving a flagd restart (see `docs/02a-*`).

## Delivery and rollback

- A code push to `main` under `poc-b/` runs the build workflow
  (`ci/build-poc-b.yml`, same shape as POC-A's `build.yml`): `go vet`,
  image build, push to `ghcr.io/yansigit/poc-b:<sha>`, then a
  `[skip ci]` commit bumping `deploy/k8s/kustomization.yaml` `newTag`.
  The workflow is not active yet — the token used to commit it lacked
  GitHub's `workflow` scope — so during the local verification the same
  steps (build tagged with the code commit SHA, bump commit) were done by
  hand.
- Argo CD syncs the new tag; the Rollout starts a canary:
  `setWeight 20 -> pause 90s -> setWeight 50 -> pause 60s -> 100`.
  Without a mesh, weight is by replica count (5 replicas).
- From step 1 a background AnalysisRun queries Prometheus every 20s for
  the canary pods' (`rollouts_pod_template_hash`) non-5xx ratio on
  `/behavior`. Pass is >= 0.95; no data also fails. Two failed
  measurements abort the update and the controller scales the canary
  to zero — stable keeps 100% of traffic, no human involved.
- Flag changes are git commits to `deploy/k8s/flags/flags.json`. They
  do not trigger CI or a canary: kustomize's hashed ConfigMap name rolls
  only flagd, and the service picks up the new value over the provider
  stream.

## Verification

Canary advance, flag flip and automatic rollback were verified on a
throwaway local k3s; the raw `kubectl` / `kubectl argo rollouts` output
is in [`docs/`](docs/README.md).

## Run it locally

```sh
infra/local/poc-b-cluster.sh up                 # k3s in Docker + Argo CD + poc-b-root
docker build --build-arg VERSION=$(git rev-parse HEAD) \
  -t ghcr.io/yansigit/poc-b:$(git rev-parse HEAD) poc-b
infra/local/poc-b-cluster.sh import ghcr.io/yansigit/poc-b:$(git rev-parse HEAD)
export KUBECONFIG=~/.kube/pocb.yaml
kubectl argo rollouts get rollout poc-b -n poc-b --watch
infra/local/poc-b-cluster.sh down
```
