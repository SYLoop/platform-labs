# EKS Operations Drill runbook

A short-lived, fully scripted run of the fleet's EKS design on a real
account: create a minimal cluster, verify the four EKS-specific surfaces,
lose a node on purpose and time the recovery, tear everything down and
prove nothing billable is left.

> **Status: package complete, live drill NOT yet run.** Everything below was
> validated offline (see [evidence/](evidence/)). No AWS call has been
> made while building it. Numbers in this runbook that come from a live run
> are marked *(live)* and are empty until the drill runs; the drill report
> template is [drill-report-template.md](drill-report-template.md).
> Side project, not a production system.

Who runs it: the account owner, or an operator acting with the owner's AWS
login session. The package never stores credentials; every script uses
whatever session `aws` currently has.

## 0. Scope, limits and the clock

| | |
|---|---|
| Account / region | `682420200839` / `us-west-2` (script refuses any other account) |
| Cluster | `eks-drill`, Kubernetes 1.34, 2 × `t3.medium`, one managed node group per AZ (`us-west-2a`, `us-west-2b`) |
| Lifetime target | **under 4 hours** (TTL tag `expires-at` = apply + 4 h) |
| Budget | $100/month account budget; estimated drill cost under $2 ([section 7](#7-cost-estimate)) |
| Not in scope | multi-region failover (the fleet drills cover that), cross-account anything |

Everything the drill creates carries the tag `drill=eks-operations-drill`
(plus `ttl-hours` and `expires-at`), and every name starts `eks-drill`.
Teardown verification finds resources by those two handles.

## 1. Preflight (about 2 minutes)

Tools on the operator machine: `aws` v2, `tofu` ≥ 1.8, `kubectl`, `helm`,
`jq`, `curl`, `python3`.

```bash
aws login            # or: aws sso login --profile <p>; export AWS_PROFILE=<p>
cd multi-region-gitops-platform/eks-drill
scripts/preflight.sh
```

Expected (the script exits 1 and stops otherwise):

```
… account=682420200839 arn=arn:aws:sts::682420200839:assumed-role/…
… budget monthly: limit 100.0 USD, actual <n>, forecast <n>
… RESULT preflight: PASS
```

It checks: login session valid; account equals `682420200839`; month-to-date
spend plus the drill estimate (default `DRILL_ESTIMATE_USD=6`, deliberately
3× the real estimate) does not exceed the budget limit; no cluster named
`eks-drill` and no resource tagged `drill=eks-operations-drill` exists.
If no AWS Budget is configured it warns; then check Cost Explorer by hand
before going on.

Also check by hand, once, in the console: EC2 service quota "Running
On-Demand Standard instances" ≥ 4 vCPU, and EIP quota ≥ 1 free.

## 2. Apply (about 15–20 minutes, *(live)*)

```bash
scripts/apply.sh           # plan only: shows the 70-resource plan, stops
scripts/apply.sh --yes     # preflight → tofu apply → bootstrap
```

`apply.sh` writes `tofu/drill.auto.tfvars` (git-ignored): your public IP as
`operator_cidr` (the only address allowed on the API endpoint), `expires_at`
(now + 4 h) and the account id as the bucket suffix. Then it runs
`tofu init`, `tofu plan -out drill.plan`, and with `--yes` applies exactly
that plan. `bootstrap.sh` follows automatically:

1. `aws eks update-kubeconfig`, wait for 2 Ready nodes.
2. Demote the default `gp2` StorageClass (legacy in-tree provisioner; `gp3`
   on the EBS CSI driver takes over, see surface 3).
3. Install Argo CD **core** (`core-install.yaml`, v3.6.3, same version as the
   local fleet): no UI/dex/server, to leave pod capacity (17 pods per
   `t3.medium`) for the add-ons and workloads.
4. Create the root Application `eks-drill-root`, passing the tofu outputs
   (VPC id, role ARNs, bucket, operator CIDR, ALB subnet CIDRs) as Helm
   parameters. This is the only object not applied by Argo CD itself.
5. Wait until all 8 Applications (root + 7 children) are Synced/Healthy.

Expected end of `bootstrap.sh`:

```
… NODES READY duration_s=<n>
… ARGOCD APPS HEALTHY (8) duration_s=<n>
NAME                                  SYNC STATUS   HEALTH STATUS
drill-aws-load-balancer-controller    Synced        Healthy
drill-edge                            Synced        Healthy
drill-irsa-probe                      Synced        Healthy
drill-platform                        Synced        Healthy
drill-tenant-alpha-foundation         Synced        Healthy
drill-tenant-alpha-ledger             Synced        Healthy
drill-tenant-alpha-web                Synced        Healthy
eks-drill-root                        Synced        Healthy
```

### What deploys, and from where (app-of-apps)

`gitops/drill-apps` is a Helm chart that renders one Argo CD Application
per workload, the same app-of-apps pattern as the fleet (the fleet's root
is `infra/argocd/multi-region-gitops-platform-root.yaml`). The workloads
are existing charts of this repo, not new ones:

| Application (wave) | Source | Surface |
|---|---|---|
| `drill-platform` (-3) | `eks-drill/gitops/platform`: `gp3` StorageClass | 3 |
| `drill-irsa-probe` (-2) | `eks-drill/gitops/irsa-probe` | 1 |
| `drill-aws-load-balancer-controller` (-2) | upstream Helm chart 3.7.0 (app v3.7.0) | 4 |
| `drill-tenant-alpha-foundation` (-1) | **existing** `deploy/charts/tenant-foundation`: namespace (PSS restricted), quota, limits, default-deny NetworkPolicies, RBAC | 2 |
| `drill-tenant-alpha-web` (0) | **existing** `deploy/charts/tenant-web` (the stateless tenant app) | 2, 4 |
| `drill-tenant-alpha-ledger` (0) | **existing** `deploy/charts/ledger` (the stateful service whose RPO the fleet drills measured), PVC | 3 |
| `drill-edge` (1) | `eks-drill/gitops/edge`: two ALB Ingresses in one group, NetworkPolicy for the ALB's ENIs | 4 |

Difference from the AKS pattern, stated plainly: the fleet's Argo CD runs
on a management cluster and reaches region clusters through cluster
Secrets (`infra/argocd/.../clusters/examples/`). For a 4-hour drill the
EKS cluster runs its own Argo CD core instead. A management-cluster Argo CD
would need the cluster endpoint reachable from the box and an IAM identity
for Argo CD, neither of which is worth building for four hours. The
registration example for the permanent setup is unchanged.

## 3. The four EKS surfaces

Each script prints `PASS`/`FAIL` lines with the expected pattern, appends
them to `evidence/run.log`, and exits 1 on any failure. Run in this order.

### 3.1 IRSA (IAM Roles for Service Accounts): `scripts/verify-irsa.sh`

What exists: S3 bucket `eks-drill-irsa-<account>` with one object
`drill/hello.txt`; role `eks-drill-irsa-s3-reader` that trusts the cluster
OIDC provider for exactly `system:serviceaccount:irsa-probe:s3-reader`
(`sub` and `aud` conditions) and allows only `s3:ListBucket` on the bucket
and `s3:GetObject` on its objects; the workload is Deployment
`irsa-probe` (AWS CLI image, non-root, PSS restricted).

| Command (run in the pod) | Expected output |
|---|---|
| `kubectl -n irsa-probe get sa s3-reader -o jsonpath='{.metadata.annotations.eks\.amazonaws\.com/role-arn}'` | `arn:aws:iam::682420200839:role/eks-drill-irsa-s3-reader` |
| `kubectl -n irsa-probe exec deploy/irsa-probe -- env \| grep WEB_IDENTITY` | `AWS_WEB_IDENTITY_TOKEN_FILE=/var/run/secrets/eks.amazonaws.com/serviceaccount/token` |
| `… -- aws sts get-caller-identity --query Arn --output text` | `arn:aws:sts::682420200839:assumed-role/eks-drill-irsa-s3-reader/botocore-session-…` |
| `… -- sh -c 'aws s3 cp "s3://$DRILL_BUCKET/drill/hello.txt" -'` | `irsa-ok eks-drill` |
| `… -- sh -c 'aws s3 ls "s3://$DRILL_BUCKET/drill/"'` | a line ending `hello.txt` |
| `… -- sh -c 'echo x \| aws s3 cp - "s3://$DRILL_BUCKET/drill/should-fail.txt"'` | `AccessDenied` (role is read-only) |
| `… -- aws s3api list-buckets` | `AccessDenied` / `not authorized` (scoped to one bucket) |

Note: the node group also uses EKS Pod Identity for the EBS CSI controller
(the fleet module's convention). IRSA is used for the probe and for the Load
Balancer Controller because that is the surface under test.

### 3.2 VPC CNI and NetworkPolicy: `scripts/verify-cni.sh`

**Correction to the design doc's premise.** The design note says "VPC CNI
does not enforce NetworkPolicy". That was true before VPC CNI 1.14; the
add-on now ships a network policy agent (eBPF) that enforces standard
Kubernetes `NetworkPolicy` when `enableNetworkPolicy=true` on EKS ≥ 1.25.
The fleet's `modules/eks-cluster` enables it and so does this drill
(`tofu/main.tf`, add-on `vpc-cni`). So the drill **tests enforcement
instead of documenting its absence**, and records the real deltas below. If
the live run shows the agent not enforcing, record that as the finding and
fall back to the documentation the design note asked for.

| Command | Expected output |
|---|---|
| `kubectl -n kube-system get ds aws-node -o jsonpath='{.status.desiredNumberScheduled} {.status.numberReady}'` | `2 2` |
| `kubectl -n kube-system get ds aws-node -o json \| jq -r '[.spec.template.spec.containers[].args // [] \| .[]] \| join(" ")'` | contains `enable-network-policy=true` |
| `kubectl -n tenant-alpha get pod -l app.kubernetes.io/name=web -o jsonpath='{.items[0].status.podIP}'` | an address inside `10.20.0.0/16` (pods use VPC IPs, no overlay) |
| curl `web:8080/health` from a pod in `tenant-alpha` | `200` (allowed by `allow-same-namespace`) |
| curl the same pod IP from a pod in namespace `drill-netpol-probe` | `000` after the 5 s timeout (dropped by `default-deny-all`) |

Delta versus AKS with Cilium (what the fleet uses there):

| | AKS + Cilium | EKS + VPC CNI network policy |
|---|---|---|
| Standard `NetworkPolicy` (L3/L4) | enforced | enforced (eBPF at the pod veth; needs Linux ≥ 5.10, AL2023 is fine) |
| FQDN / DNS-name egress rules | `CiliumNetworkPolicy` | not available |
| L7 (HTTP) rules, cluster-wide policy | yes | no (only namespaced `NetworkPolicy`) |
| Flow visibility | Hubble | node-level flow logs via the agent, VPC flow logs off in the drill |
| Pod IPs | overlay range | VPC addresses, **so the VPC CIDR is the pod CIDR** |

The last row has a concrete consequence found while building this: the
tenant foundation's `allow-external-ingress` excludes the "pod CIDR" so
other tenants cannot use it as a side door. On EKS that CIDR is the whole
VPC, and an ALB's ENIs are VPC addresses, so the ALB would be blocked by
the default-deny. `gitops/edge` therefore adds `allow-alb-ingress`, which
admits only the two ALB subnets, only TCP 8080, only the web and ledger
pods. Surface 4 proves it works.

### 3.3 EBS CSI: `scripts/verify-ebs.sh`

What exists: the `aws-ebs-csi-driver` add-on, its role (Pod Identity,
`AmazonEBSCSIDriverPolicy`), StorageClass `gp3` (default, encrypted,
`WaitForFirstConsumer`), and the stateful `ledger` Deployment with a PVC.
EKS's built-in default `gp2` class uses the legacy in-tree provisioner, so
`bootstrap.sh` demotes it; otherwise the PVC would not use the CSI driver.

| Command | Expected output |
|---|---|
| `kubectl get sc` (default one) | `gp3 (default)   ebs.csi.aws.com` |
| `kubectl -n kube-system get deploy ebs-csi-controller` | `2/2` available |
| `kubectl -n tenant-alpha get pvc ledger-data -o jsonpath='{.status.phase}'` | `Bound` |
| `aws ec2 describe-volumes --volume-ids <vol> --query 'Volumes[0].[VolumeType,Encrypted,State]' --output text` | `gp3  True  in-use` |
| volume AZ vs the pod's node `topology.kubernetes.io/zone` label | equal |
| `kubectl -n tenant-alpha rollout restart deploy/ledger`, read `/data/ledger.txt` again | last sequence number **greater** than before, same file (data survived) |

### 3.4 AWS Load Balancer Controller (ALB): `scripts/verify-alb.sh`

What exists: the controller (IRSA role with the upstream policy for the
pinned controller version), Ingress `web` (path `/`) and Ingress `ledger`
(path `/ledger.txt`) in one ingress group → **one** ALB, `internet-facing`,
`target-type: ip`, accepting only the operator's `/32`
(`inbound-cidrs`), tagged `drill=eks-operations-drill`.

| Command | Expected output |
|---|---|
| `kubectl -n kube-system get deploy aws-load-balancer-controller` | `1/1` available |
| `kubectl -n tenant-alpha get ingress web -o jsonpath='{.status.loadBalancer.ingress[0].hostname}'` | `k8s-eksdrill-….us-west-2.elb.amazonaws.com` (appears within a few minutes) |
| `aws elbv2 describe-load-balancers … --query 'LoadBalancers[0].[Scheme,Type,State.Code]'` | `internet-facing application active` |
| `aws elbv2 describe-target-health` over the 2 target groups | 3 targets `healthy` (2 web pods + 1 ledger pod), target type `ip` |
| `curl -s http://<alb>/health` | HTTP `200` |
| `curl -s http://<alb>/` | body contains `Name: tenant-alpha@eks-drill` |
| `curl -s http://<alb>/ledger.txt \| tail -1` | `<seq> <epoch_ms> <iso> eks-drill` |

## 4. Timed failure drill: lose the node that holds the ledger

Same format as the fleet's [dr-drill-results.md](../../docs/dr-drill-results.md):
a probe samples from outside the cluster every 0.5 s, T0 is the moment the
failure is injected, RTO is T0 → first correct read, RPO is derived from the
ledger's own record timestamps.

What is different from the fleet drills, honestly: those killed a *region*
and restored from a backup. A single cluster cannot fail over to itself, so
the drill kills a *node* (one AZ), and the stateful tier recovers by its
EBS volume being re-attached rather than by restore. The expected RPO is
therefore 0 records of data lost; the interesting numbers are the RTO and
the web error count.

```bash
scripts/drill-node-failure.sh --yes
```

1. Identify the node and AZ that run the ledger, and its EC2 instance.
2. Start the probe (web `/health` and `/ledger.txt` through the ALB, 0.5 s).
3. After a 15 s baseline: `aws ec2 terminate-instances` on that instance.
   T0 is when the call returns.
4. The ledger pod is rescheduled. Its volume is **AZ-bound**, so it can
   only run in the same AZ; with one node group per AZ the pod waits for the
   node group to replace the instance. That wait is the finding.
5. RTO = T0 → first `200` from `/ledger.txt` after T0. The script then
   prints the summary: RTO, last record before T0 and first record after,
   records not written during the outage, failed web samples after T0.

Targets to compare against, set before running (not met-or-else claims):
web failed samples ≤ 2 intervals of the ALB health check (2 × 5 s window
for deregistration); ledger RTO dominated by node replacement + attach
(expect minutes, not seconds, unlike the 40 s scripted region restore).
*(live)* Measured: `<fill from summary.txt>`.

## 5. Teardown (about 10–15 minutes) and verification

```bash
scripts/teardown.sh --yes
```

Order matters, because the controllers must delete what they created before
the cluster is destroyed (otherwise the ALB, target groups and EBS volumes
are orphaned and keep billing):

1. Argo CD: stop auto-sync, delete the root Application.
2. `kubectl delete ingress --all` in `tenant-alpha`; wait until no `k8s-*`
   load balancer exists (the controller deletes the ALB and target groups).
3. `kubectl delete pvc --all`; wait (reclaimPolicy `Delete` removes the EBS volume).
4. `tofu destroy` (cluster, node groups, NAT, EIP, VPC, roles, OIDC
   provider, log group, bucket with `force_destroy`).
5. `scripts/verify-teardown.sh` (also runnable alone, read-only).

### Residual-resource checklist

`verify-teardown.sh` prints one `CLEAN`/`RESIDUAL` line per class and exits
1 if any residual remains. Expected: 18 `CLEAN` lines (19 when `tofu init` has run in `tofu/`, which adds the state check) and
`RESULT teardown-verification: CLEAN`.

| # | Class | Why it can be left behind | Query (all read-only) |
|---|---|---|---|
| 1 | EKS cluster | destroy failed midway | `aws eks list-clusters` (prefix `eks-drill`) |
| 2 | Managed node groups | idem | `aws eks describe-nodegroup` |
| 3 | EC2 instances (by drill tag) | ASG outlived the cluster | `describe-instances`, states ≠ terminated |
| 4 | EC2 instances (by `eks:cluster-name`) | idem | same, other tag |
| 5 | **ALB / NLB** | Ingress deleted after the cluster | `elbv2 describe-load-balancers` (`k8s-*`) |
| 6 | Target groups | ALB removed, TGs kept | `elbv2 describe-target-groups` (`k8s-*`) |
| 7 | **EBS volumes** (any state) | PVC deleted after the cluster; CSI volumes carry the drill tag and the `ebs.csi.aws.com/cluster` tag | `ec2 describe-volumes`, 3 filters |
| 8 | EBS snapshots | none are created, checked anyway | `describe-snapshots` |
| 9 | **NAT gateways** (not `deleted`) | $0.045/h each | `describe-nat-gateways` |
| 10 | Elastic IPs | NAT EIP not released | `describe-addresses` |
| 11 | VPCs | dependencies (ENIs, SGs) blocked the delete | `describe-vpcs` |
| 12 | Network interfaces | VPC CNI ENIs of the cluster | `describe-network-interfaces` |
| 13 | Security groups | the LBC's and cluster SGs | `describe-security-groups` |
| 14 | CloudWatch log groups | `/aws/eks/eks-drill/*` | `logs describe-log-groups` |
| 15 | IAM roles `eks-drill*` | | `iam list-roles` |
| 16 | IAM OIDC providers (drill tag) | | `iam list-open-id-connect-providers` |
| 17 | S3 bucket `eks-drill-irsa-*` | | `s3api list-buckets` |
| 18 | **Catch-all: anything with tag `drill=eks-operations-drill`** | any type, including ones this list forgot | `resourcegroupstaggingapi get-resources` |
| 19 | tofu state entries | destroy incomplete | `tofu state list` |

If something remains: delete it by hand (console or CLI), re-run
`verify-teardown.sh`, and write what happened in the report. Then, the next
day, check Cost Explorer filtered on the tag for the real bill. (Cost
Explorer lags by about a day; tag-based cost needs the tag activated as a
cost allocation tag in Billing, which is a one-time console step.)

Safety net for a forgotten cluster: the TTL tag `expires-at` is on every
resource. `scripts/verify-teardown.sh` can be run from any shell at any time
and lists whatever still exists.

## 6. What was verified offline vs. what only the live run can show

| Item | Offline result (this repo, [evidence/](evidence/)) | Gated on a live account |
|---|---|---|
| Configuration is valid | `tofu validate` PASS, `tofu fmt`, tflint (terraform + aws rulesets) PASS, trivy HIGH/CRITICAL PASS with 3 documented exceptions | |
| `tofu plan` | **PASS, 70 resources to add**, run against a local moto mock with dummy keys (nothing reaches AWS) | Anything the mock cannot check: real AMI/add-on versions for 1.34, service quotas, IAM propagation, EKS API validation, real data sources |
| Plan-verified parts | VPC, subnets, NAT, EIP, routes, EKS cluster and node-group *arguments*, add-on configuration JSON, IAM roles and trust policies, S3 bucket, tags | |
| Apply-only parts | | Cluster creation time, node join, add-on health, OIDC thumbprint trust, the Pod Identity association taking effect |
| Manifests | `kubeconform -strict`: 31 resources in 7 files valid (incl. Argo CD Application/AppProject CRDs); helm lint on 4 charts | Admission by a real EKS API server |
| Scripts | shellcheck clean; 20 mocked tests (preflight guards, teardown dry behaviour, residual detection incl. false-negative checks, read-only guarantee) | Behaviour against the real AWS CLI output |
| Kubernetes behaviour | [local k3s rehearsal](evidence/local-rehearsal.md): everything deploys under PSS restricted, PVC binds, ledger restart measured | EBS CSI, ALB, IRSA, VPC CNI enforcement, node loss: **all four surfaces and the drill are gated** |

The first offline plan caught a real defect that `tofu validate` did not
(`encryption_config = {}` makes the EKS module emit a block without a key
ARN; the fix is `null`).

## 7. Cost estimate

`scripts/cost-estimate.py 4` (prices from the AWS Price List bulk files for
us-west-2 pulled 2026-12-03: EC2 published 2026-12-01, EKS 2026-11-11, ELB
2026-11-25, VPC 2026-11-30). It is an estimate, not a quote.

| Item | Rate | Qty | $/hour |
|---|---|---|---|
| EKS control plane | $0.10 per cluster-hour | 1 | 0.1000 |
| EC2 `t3.medium` Linux on-demand | $0.0416 per hour | 2 | 0.0832 |
| NAT gateway | $0.045 per hour | 1 | 0.0450 |
| ALB | $0.0225 per hour | 1 | 0.0225 |
| ALB LCU | $0.008 per LCU-hour | ~1 | 0.0080 |
| Public IPv4 in use | $0.005 per address-hour | 3 (NAT EIP + 2 ALB nodes) | 0.0150 |
| EBS gp3 | $0.08 per GB-month | 41 GB (2 × 20 GiB roots + ledger 1 GiB) | 0.0045 |
| **Total** | | | **$0.2782 / hour** |

| Window | Cost |
|---|---|
| 1 hour | $0.28 |
| 2 hours (a smooth run) | $0.56 |
| **4 hours (target ceiling)** | **$1.11** |
| + usage items (worst case): NAT data ~3 GB $0.14, CloudWatch Logs ~1 GB $0.50 | **$1.75 total, 1.7% of the $100/month budget** |

What would move it: a cluster left running costs about $6.68/day; NAT with
heavy image pulls costs $0.045/GB; Kubernetes versions out of standard
support cost $0.50/hour extra on the control plane (1.34 is current in the
design, check support dates before running). The drill uses on-demand
instances (Spot would complicate the node-loss drill) and a single NAT
gateway (the fleet module uses one per AZ for resilience).

## 8. Decisions not in the design note

* Standalone tofu root instead of a call to `modules/eks-cluster`: the module
  fixes production settings (3 AZs, NAT per AZ, flow logs, KMS, deletion
  protection, m7i nodes) and everything must live under `eks-drill/`. The
  same community modules and add-on conventions are used.
* Argo CD **core** on the drill cluster instead of the fleet's management
  Argo CD (see section 2).
* One node group per AZ so the node-loss drill is exact and the EBS AZ-bound
  behaviour is visible.
* No KMS key, SSE-S3 for the bucket: a customer key would survive the
  teardown and break "no residual resources" (trivy exceptions are recorded
  in `tofu/.trivyignore` with reasons).
* VPC CNI enforcement is tested rather than documented as absent (3.2).
* Added NetworkPolicy `allow-alb-ingress` (3.2) instead of editing the shared
  `tenant-foundation` chart.
* A second Ingress for `/ledger.txt` so the stateful tier can be probed from
  outside during the drill.
