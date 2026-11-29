# Cloud cluster registrations (examples, not applied)

Templates for registering the OpenTofu-built regions
(`multi-region-gitops-platform/infra/tofu/live/`) with the management
Argo CD. They carry no secrets: AKS uses Entra ID workload identity via
kubelogin, EKS uses an IAM role via Argo CD's `awsAuthConfig`. The
labels/annotation are the contract the ApplicationSets select on:

| Key | Meaning |
|---|---|
| label `platform-labs.dev/fleet: multi-region` | cluster takes tenant workloads and Velero |
| label `platform-labs.dev/region: <region>` | fleet region name; `deploy/failover/primary.yaml` refers to it |
| annotation `platform-labs.dev/backup-s3-url` | S3 endpoint for the fleet backup location (local MinIO only) |

The local drill registers its two k3s regions with the same keys, using
ServiceAccount tokens created by `infra/local/multi-region.sh` (never
written to git or printed).
