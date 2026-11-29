# Progressive Delivery Platform

Canary releases with **Argo Rollouts**, server-side feature flags with
**OpenFeature + flagd**, and **automatic rollback** when the canary's
Prometheus metrics go bad — layered on the same GitOps flow as the Agentic Retrieval Platform
(GitHub Actions -> GHCR -> kustomize tag bump -> Argo CD).

Personal side project; verified on a throwaway local k3s cluster
(see `docs/`).

## What's here

```
progressive-delivery-platform/
├── app/              Go HTTP service (OpenFeature flagd provider, Prometheus metrics)
├── Dockerfile        static binary on distroless/static:nonroot (~8 MB)
(CI workflow: .github/workflows/progressive-delivery-platform.yml)
├── deploy/k8s/       Kustomize manifests Argo CD syncs
│   ├── rollout.yaml            Rollout: 20% -> 50% -> 100% with pauses, background analysis
│   ├── analysis-template.yaml  Prometheus success-rate gate (canary pods only)
│   ├── services.yaml           progressive-delivery-platform / progressive-delivery-platform-stable / progressive-delivery-platform-canary
│   ├── flagd.yaml              flagd Deployment + Service
│   ├── flags/flags.json        flag definitions (the "new-behavior" flag)
│   └── loadgen.yaml            synthetic traffic so the gate has data
└── docs/             raw proof output from the local verification
```

Cluster add-ons are Argo CD Applications from pinned upstream Helm
charts: the Argo Rollouts controller in `infra/argocd/progressive-delivery-platform/`
(app-of-apps root: `infra/argocd/progressive-delivery-platform-root.yaml`),
and the lean shared Prometheus (server only, 10s scrapes, 6h
in-memory retention, resource limits set) in `infra/argocd/observability/`
(root: `infra/argocd/observability-root.yaml`), which every project uses.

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

- A code push to `main` under `progressive-delivery-platform/` runs the build workflow
  (`.github/workflows/progressive-delivery-platform.yml`, same shape as
  `.github/workflows/agentic-retrieval-platform.yml`): `go vet`, image
  build, push to `ghcr.io/yansigit/progressive-delivery-platform:<sha>`,
  then a `[skip ci]` commit bumping `deploy/k8s/kustomization.yaml`
  `newTag`. The first local verification ran those same steps by hand.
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
infra/local/cluster.sh up observability progressive-delivery-platform   # k3s + Argo CD + shared Prometheus + its root app
docker build --build-arg VERSION=$(git rev-parse HEAD) \
  -t ghcr.io/yansigit/progressive-delivery-platform:$(git rev-parse HEAD) progressive-delivery-platform
infra/local/cluster.sh import ghcr.io/yansigit/progressive-delivery-platform:$(git rev-parse HEAD)
export KUBECONFIG=~/.kube/platform-labs.yaml
kubectl argo rollouts get rollout progressive-delivery-platform -n progressive-delivery-platform --watch
infra/local/cluster.sh down
```
