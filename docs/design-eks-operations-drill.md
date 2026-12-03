# Design — EKS Operations Drill Package

Status: design handed to grokbot 2026-12-03. Build order 2 of 4.
Repo home: platform-labs, inside `multi-region-gitops-platform/` (new subdir `eks-drill/`).

## Why

Gap source: Jane 240082 ideal-gaps (2026-11-29) and the standing EKS/ECS gap. The candidate operates AKS in production; the Multi-Region GitOps Platform already ships an OpenTofu EKS module that was validated but never applied. This package turns "module validated" into "EKS operated end to end" via a short-lived, fully scripted drill.

## Hard constraint

The live apply runs against the USER's own AWS account (682420200839). The builder (grokbot) must NOT apply anything to AWS and must NOT use any credentials. The builder's deliverable is the complete, ready-to-run package; the live drill itself is executed later by Muse with the user's AWS login session. Account guardrails from the live environment apply to the runbook: Lambda concurrency is irrelevant here, but the $100/month budget is real — the drill must be short-lived (target under 4 hours of cluster lifetime) and teardown must be scripted and verified.

## Deliverables (all code + docs, nothing applied)

1. OpenTofu configuration for a minimal drill cluster: EKS (2 managed nodes, smallest viable instance type), VPC wiring per the module's existing conventions, tagged for the drill with an obvious name and a TTL tag.
2. EKS-specific surface checklist, each with the manifest/config that exercises it:
   - IRSA: one workload with a service account bound to a scoped IAM role (S3 read on one drill bucket).
   - VPC CNI: default networking verified; one NetworkPolicy-enforcing note (VPC CNI does not enforce; document the delta vs AKS/Cilium honestly in the runbook).
   - EBS CSI driver: one PVC-backed stateful workload.
   - AWS Load Balancer Controller: one ALB-ingress exposed service.
3. Argo CD application definitions deploying an EXISTING platform workload (reuse a service from this repo, e.g., the GitOps demo workload) to the EKS cluster via the same app-of-apps pattern as AKS.
4. Drill runbook (markdown): preflight (aws login session, budget check), apply steps, the four surface verifications with the exact commands and expected outputs, a timed failover/DR step reusing the platform's existing drill format, teardown steps, and a post-teardown verification (no residual billable resources: node groups, ALB, EBS volumes, NAT gateway if any).
5. Cost estimate section in the runbook: per-hour and total expected cost of the drill window, computed from current AWS pricing for the chosen instance types, stated as an estimate.
6. Evidence template: the drill report format (timestamps, measured timings, screenshots/log excerpts) matching how the AKS drills were reported (recovery 12.7 min → 40 s style, numbers only from the actual run).

## Acceptance criteria (for the package, verifiable without AWS)

- `tofu validate` and `tofu plan` in a sandbox with dummy credentials pass structurally (plan may fail on data sources needing a real account; document exactly which parts are plan-verified vs apply-only).
- All manifests pass schema validation (kubeconform or equivalent).
- Runbook reviewed against the four surface items: every item has a command and an expected output.
- Teardown section includes the residual-resource checklist.

## CV framing (only after the live drill actually runs)

No CV change from the package alone. After the live run: extend the Multi-Region GitOps Platform bullet with the EKS drill facts and measured numbers.
