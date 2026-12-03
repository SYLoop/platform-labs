# EKS Operations Drill

A short-lived, fully scripted drill that operates the fleet's EKS design on a
real AWS account, then removes it and proves nothing billable is left.
Personal side project; **the package is complete and validated offline, the
live drill has not been run** (it needs an AWS login session, see Gates).

Runbook: [docs/runbook.md](docs/runbook.md). Report format:
[docs/drill-report-template.md](docs/drill-report-template.md). Offline
evidence: [docs/evidence/](docs/evidence/).

## Layout (3 layers, as in the rest of the repo)

```
tofu/        layer 1 (OpenTofu): VPC, EKS (2 nodes, 1 per AZ), add-ons, IRSA roles, drill bucket, TTL tags
gitops/      layers 2-3 (Argo CD): app-of-apps chart + the drill's own small charts;
             workloads reuse ../deploy/charts (tenant-foundation, tenant-web, ledger)
scripts/     preflight, apply, bootstrap, verify-{irsa,cni,ebs,alb}, drill-node-failure,
             teardown, verify-teardown, cost-estimate, validate, offline-plan
tests/       mocked tests for the scripts (aws is a stub)
docs/        runbook, report template, evidence
```

## Check it without AWS

```bash
scripts/validate.sh          # fmt, validate, tflint, trivy, helm, kubeconform, shellcheck, tests, offline plan
scripts/cost-estimate.py 4   # cost of a 4 h window
```

`validate.sh` needs `tofu`, `tflint`, `trivy`, `helm`, `kubeconform`,
`shellcheck` and `pip install 'moto[server]' boto3`. The offline plan sends
every AWS call to a local moto server with the keys `dummy`; a dead proxy is
set so nothing can reach the real AWS. There is no apply path in it. CI runs
the same script (job `eks-drill` in
`.github/workflows/multi-region-gitops-platform.yml`).

## Gates

| Gate | Step that unblocks it |
|---|---|
| Live apply, the four surface verifications, the node-loss drill, measured teardown and the real cost | The account owner (or an operator with the owner's login) runs `aws login` against account 682420200839, then `scripts/preflight.sh` and `scripts/apply.sh --yes` (runbook sections 1-5). |
| CV change | Only after the live run; add the measured numbers from the drill report. |

Safety: scripts refuse any account other than 682420200839, the API
endpoint accepts only the operator's /32, and every resource is tagged
`drill=eks-operations-drill` with an `expires-at` time.
