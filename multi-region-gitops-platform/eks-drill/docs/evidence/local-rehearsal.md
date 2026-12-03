# Local rehearsal of the Kubernetes side (k3s in Docker, 2026-12-03)

What this is: the drill's Kubernetes manifests applied to a throwaway k3s
(`infra/local/cluster.sh`, `NAME=eks-drill-rehearsal INSTALL_ARGOCD=0`,
v1.37.2) to prove they deploy and behave. It is **not** an EKS test: there
is no EBS CSI, no ALB, no IRSA, no VPC CNI here. The box kernel cannot
enforce NetworkPolicy (see `multi-region-gitops-platform/README.md`), so
policies were applied but not tested for enforcement.

Command: `scripts/render.sh /tmp/rr`, then `kubectl apply -f` of the
rendered foundation, irsa-probe, web, ledger and edge files.

| Check | Result (measured) |
|---|---|
| Objects created | 22 (namespaces, 5 NetworkPolicies, quota, limits, RBAC, 2 Services, 3 Deployments, PVC, 2 Ingresses) |
| `tenant-alpha` PSS `restricted` admits web, ledger, curl probe pod | yes, no warnings |
| `irsa-probe` PSS `restricted` admits the aws-cli pod (runs as uid 10001) | yes: `id -u` = 10001 |
| aws-cli image runs | `aws-cli/2.31.8 Python/3.13.7` (public.ecr.aws/aws-cli/aws-cli:2.31.8) |
| Apply to all Deployments Ready | web 2/2, ledger 2/2 containers, irsa-probe 1/1 in **7 s** (images cached after the first pull) |
| PVC | `ledger-data` Bound (local-path, the stand-in for gp3) |
| Ingress objects accepted with `ingressClassName: alb` and no controller | yes (they stay address-less, as expected) |

## Finding: ledger graceful pod delete

`kubectl delete pod -l app.kubernetes.io/name=ledger` (writer at #8): both
containers Ready again after **30.8 s**. The writer is `sh` as PID 1 and
ignores SIGTERM, so every pod deletion waits the full 30 s
`terminationGracePeriodSeconds` before SIGKILL. The sequence then showed 14
gaps because the replacement pod started writing to the same local-path
volume while the old pod was still terminating (two writers on one host
path, which local-path allows). On EKS the volume is EBS (`ReadWriteOnce`,
attach exclusive), so the new pod cannot attach until the old one is gone,
and this overlap cannot happen; the 30 s grace is still part of any
graceful ledger move. A node loss (the drill) skips the grace period.
The shared `ledger` chart was not changed (the drill may only add files
under `eks-drill/`).
