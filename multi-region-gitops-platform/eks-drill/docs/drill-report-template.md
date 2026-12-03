# EKS Operations Drill report: <date>, times in <zone>

Copy this file to `docs/drill-report-<date>.md` and fill every `<…>` from
`evidence/run.log` and `evidence/node-failure-*/summary.txt`. **Numbers only
from the actual run**; leave a cell as `n/a (not run)` rather than
estimating. Same shape as `../../docs/dr-drill-results.md`.

**Setup.** Account `<id>`, region `<us-west-2>`, cluster `eks-drill`,
Kubernetes `<1.34.x>`, 2 × `t3.medium` (one per AZ `<a>`, `<b>`), applied by
`<operator/session>`, commit of this repo `<sha>`, tofu `<version>`.

## Timeline (from run.log)

| Event | Timestamp | Duration |
|---|---|---|
| preflight PASS | `<ts>` | |
| `tofu apply` start → done | `<ts>` → `<ts>` | `<s>` |
| 2 nodes Ready | `<ts>` | `<s>` since apply done |
| Argo CD apps (8) Synced/Healthy | `<ts>` | `<s>` |
| surface 1 IRSA verify | `<ts>` | PASS/FAIL, `<n>` checks |
| surface 2 VPC CNI verify | `<ts>` | PASS/FAIL |
| surface 3 EBS CSI verify | `<ts>` | PASS/FAIL |
| surface 4 ALB verify | `<ts>` | PASS/FAIL; ALB hostname wait `<s>` |
| node-failure drill T0 | `<ts>` | |
| teardown start → tofu destroy done | `<ts>` → `<ts>` | `<s>` |
| verify-teardown | `<ts>` | CLEAN / `<n>` residual |
| **Cluster lifetime** (apply start → destroy done) | | **`<h:mm>`** (target < 4 h) |

## Node-failure drill (summary.txt)

| | Result |
|---|---|
| Victim | node `<name>`, AZ `<az>`, instance `<id>` |
| Web: samples after T0 / failed | `<n>` / `<n>` (first/last failed at +`<s>` / +`<s>`) |
| **Ledger RTO** (T0 → first correct read) | **`<s>`** |
| Where the time went | node replacement `<s>` (nodes timeline in events.log), PVC attach + pod start `<s>` |
| Last record read before T0 | `#<seq>` `<record>` |
| First record after recovery | `#<seq>` `<record>` |
| Records not written during the outage | `<n>` (outage `<s>` ÷ 2 s writer interval = `<n>` expected) |
| Records lost from before T0 | `<n>` (expected 0: the EBS volume persists) |

Comparison with the local fleet drills (12 min 40 s unscripted → 40.4 s
scripted): `<one honest sentence; the EKS case is a node loss with a
persistent EBS volume, not a region loss with a restore>`.

## Surface results

Paste the PASS/FAIL lines of each verify script (`grep -E 'PASS|FAIL|RESULT' evidence/run.log`).

## Cost

Estimate (scripts/cost-estimate.py `<hours>`): `$<x>`. Actual from Cost
Explorer, filtered on tag `drill=eks-operations-drill`, available after
`<24 h>`: `$<y>`.

## Surprises and fixes

`<what did not work first time, what was changed in git, commit sha>`

## Screenshots / log excerpts

`<ALB target group health, kubectl get nodes/pvc/ingress, verify-teardown CLEAN>`
