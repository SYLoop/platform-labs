# Service Mesh Governance Platform

A personal platform-engineering project. It adds zero-trust networking
and policy-as-code to a Kubernetes cluster, and every piece is
reconciled by Argo CD:

* **Istio (sidecar mode)** enforces STRICT mTLS mesh-wide
  (`PeerAuthentication`). `AuthorizationPolicy` objects deny by default
  and then allow specific SPIFFE identity, method and path combinations.
* **OPA Gatekeeper** carries a small policy library of five
  ConstraintTemplates: required owner/app labels, no floating image
  tags, CPU/memory limits required, no privileged containers, and
  allowed registries. Each rule runs twice:
  * **enforced** (`deny`) in the governed workload namespaces;
  * **audit-only** (`dryrun`) across the whole cluster, so existing
    violations are listed without blocking anything.
* **The Trivy gate in GitHub Actions** fails the image build on HIGH or
  CRITICAL vulnerabilities that have a fix available, and fails the
  config/IaC scan (Dockerfile, manifests, Argo CD apps) on HIGH or
  CRITICAL misconfigurations. Only an image that passed the gate is
  pushed and rolled out by tag bump. A report-only job applies the same
  gate to the other projects' published images.
* **Sample workload (`app/`, Go):**
  * `storefront` calls `inventory`;
  * `intruder` is a meshed identity with no grant;
  * `legacy-client` sits outside the mesh.

  One distroless image runs all of them.

Everything was verified on a local k3s-in-Docker cluster. Raw output is
in [docs/proofs/](docs/proofs/) and indexed in [docs/README.md](docs/README.md).

## Layers

| Layer | Where | What |
|---|---|---|
| 1. Cluster | `infra/local/cluster.sh` (local) / `infra/ansible` (servers) | k3s + Argo CD, cluster registration |
| 2. GitOps | `infra/argocd/service-mesh-governance-platform*` | root app, AppProject, one Application per component, ordered by sync wave |
| 3. Platform and workload | `service-mesh-governance-platform/deploy/` | `mesh/` (namespaces, STRICT mTLS, AuthorizationPolicies), `gatekeeper/` (templates + constraints), `workload/` (sample services) |

| Wave | Application | Source |
|---|---|---|
| -1 | AppProject `service-mesh-governance-platform` | git |
| 0 | `smgp-istio-base`, `smgp-gatekeeper` | Istio chart 1.32.0 (blob.istio.io), Gatekeeper chart 3.23.1 |
| 1 | `smgp-istiod` | Istio chart 1.32.0, small requests, `global.nativeNftables: true` |
| 2 | `smgp-mesh-baseline`, `smgp-policy-library` | `deploy/mesh`, `deploy/gatekeeper` |
| 3 | `smgp-workload` | `deploy/workload` (image tag bumped by CI) |

A cold start converges with no manual steps, for three reasons:

* Later waves retry.
* Every constraint carries `SkipDryRunOnMissingResource`, because its
  kind only exists after Gatekeeper compiles the template.
* The sidecar injector webhook fails closed, so workload pods only start
  once they can be injected.

## Security model

```
legacy-clients (no sidecar) --plaintext--X  STRICT mTLS: connection reset
mesh-demo/intruder  --mTLS GET /items-->  inventory : 403 RBAC: access denied
mesh-demo/intruder  --mTLS GET /checkout--> storefront --mTLS GET /items--> inventory : 200
                                              (sa/storefront is the only principal inventory allows)
```

* Identities are SPIFFE IDs issued by istiod's CA:
  `spiffe://cluster.local/ns/<ns>/sa/<serviceaccount>`.
* Each service echoes the caller identity it received in
  `X-Forwarded-Client-Cert`, so the proofs show who called whom.
* Gatekeeper enforces in namespaces labelled
  `platform-labs.dev/governance=enforce` and audits everywhere except
  `gatekeeper-system`. Audit runs every 30 s; results are in each
  constraint's `.status.violations`.

### Pod Security and the sidecar

There is no Istio CNI node agent here, so the injected `istio-init`
container needs `NET_ADMIN`/`NET_RAW`. Pod Security `baseline` and
`restricted` forbid that.

* `mesh-demo` therefore enforces PSS `privileged` and warns at
  `restricted`. Gatekeeper still forbids privileged containers there.
* `legacy-clients` (no mesh) enforces PSS `restricted`.
* In production, the Istio CNI agent (or ambient mode) removes the
  capability need, and the namespace can return to `restricted`.

## This box's kernel and the mesh

The verification host's kernel (6.12) lacks `xt_owner`, `xt_mark`,
`xt_multiport` and `ip_set`. Istio's classic `iptables` redirect uses
`-m owner`, so we did not try it. Istio 1.32 can instead program the
redirect with **native nftables** (`global.nativeNftables: true`), which
uses nft's own `skuid`/`redirect` expressions. That works here, as the
`istio-init` log in `docs/proofs/mtls.txt` shows. So:

* sidecar interception, STRICT mTLS and L7 authorization were fully
  exercised;
* nothing in this project had to be marked "not proven".

(Kubernetes NetworkPolicy is still not enforceable on this kernel; see
the Multi-Region GitOps Platform README. The mesh's L7 AuthorizationPolicy
does not depend on it.)

## CI (`.github/workflows/service-mesh-governance-platform.yml`)

* **verify:**
  * Go vet and tests.
  * kustomize render, then kubeconform (core + Istio CRD schemas).
  * `istioctl validate`.
  * `gator verify`: 5 templates × compliant and violating fixtures.
  * A `gator test` showing the real workload passes the enforced
    constraints.
  * Trivy config.
* **image:**
  * Build, then the **Trivy image gate**.
  * Smoke test (non-root, read-only root filesystem).
  * Push to GHCR with the commit SHA and bump the tag; this happens only
    on main with the default base.
  * `workflow_dispatch` with `base_image=<old image>` proves the gate
    fails; such a build is never pushed.
* **platform-images:** the same gate, report-only, on
  `agentic-retrieval-platform`, `progressive-delivery-platform` and
  `real-time-decisioning-platform`. It cannot fail their pipelines.

## Run it locally

```
infra/local/cluster.sh up service-mesh-governance-platform
kubectl -n mesh-demo exec deploy/intruder -c app -- /mesh-demo get http://inventory/items     # 403
kubectl -n mesh-demo exec deploy/storefront -c app -- /mesh-demo get http://inventory/items   # 200
infra/local/cluster.sh down
```

No shared service is needed: the mesh and the policy engine run inside
the cluster.
