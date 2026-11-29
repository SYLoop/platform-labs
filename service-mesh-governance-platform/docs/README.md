# Verification (raw output)

All captured on 2026-11-29 (CST, America/Resolute) on a fresh local
k3s-in-Docker cluster (`infra/local/cluster.sh up
service-mesh-governance-platform`), Argo CD v3.6.3, at commit c41738c
(image 9f88c6d). Envoy access-log timestamps are UTC.

| File | Shows |
|---|---|
| [proofs/argocd-status.txt](proofs/argocd-status.txt) | all 7 Applications Synced/Healthy, pods, resource usage |
| [proofs/mtls.txt](proofs/mtls.txt) | STRICT mTLS: plaintext from a non-mesh pod reset; meshed calls carry SPIFFE identities; workload cert SANs (istioctl proxy-config secret); `istioctl x describe` (mode STRICT); PERMISSIVE control in a scratch namespace; nftables interception on this kernel |
| [proofs/authorization.txt](proofs/authorization.txt) | default-deny AuthorizationPolicies: `403 RBAC: access denied` for sa/intruder and for a non-granted path, 200 for sa/storefront, Envoy `rbac_access_denied_matched_policy[none]` |
| [proofs/gatekeeper-admission.txt](proofs/gatekeeper-admission.txt) | deny messages for each violating fixture, a multi-violation pod, the compliant fixture admitted, audit-only outside governed namespaces |
| [proofs/gatekeeper-audit.txt](proofs/gatekeeper-audit.txt) | audit results: existing violations in argocd/kube-system/istio-system, 0 in the governed namespaces |
| [proofs/trivy-gate.txt](proofs/trivy-gate.txt) | CI: gate passed on the real image (pushed), FAILED on an `alpine:3.10` base (CVE-2021-36159, not pushed), report-only scan of the other projects' images |
