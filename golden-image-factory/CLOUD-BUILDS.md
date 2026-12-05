# Cloud builds runbook (not yet run live)

> **Status: validate-clean only.** These templates have **never been built
> live**. Nothing in this side project holds or uses cloud credentials, and no
> cloud resources have been created. Evidence:
> [`reports/cloud/validate.txt`](reports/cloud/validate.txt) (`packer validate`
> and `packer fmt -check` against both templates).

The cloud variants reuse the same Ansible `linux-baseline` role as the local
QEMU build, so a cloud image gets the same hardening and the same compliance
check (`--check` mode, 0 changed = no drift).

| Template | Builder | Output | Auth (owner runs it) |
|---|---|---|---|
| `packer/cloud/ubuntu-azure.pkr.hcl` | `azure-arm` | Managed image `ubuntu-base-<version, dots as dashes>` in `rg-golden-images` | `az login` (Azure CLI auth, `use_azure_cli_auth = true`) |
| `packer/cloud/ubuntu-aws.pkr.hcl` | `amazon-ebs` | AMI `ubuntu-base-<version>` (encrypted gp3, IMDSv2 required) | `aws sso login` / `aws login` (SDK default chain) |

Both start from Canonical's Ubuntu 24.04 LTS image (Azure marketplace
`Canonical:ubuntu-24_04-lts:server`; AWS `source_ami_filter` on owner
`099720109477`), then run the same provisioner chain as the local build:
`scripts/bootstrap.sh` → Ansible `linux-baseline` → `scripts/cleanup.sh`.

## Prerequisites (owner, one-time)

- **Azure:** a personal subscription (never an employer tenant), a resource
  group for images, and an identity with *Contributor* on that group.
  ```bash
  az login
  az group create -n rg-golden-images -l canadacentral
  ```
- **AWS:** a personal account, a profile with permission to run the
  [Packer minimal IAM policy](https://developer.hashicorp.com/packer/integrations/hashicorp/amazon#iam-task-or-instance-role)
  in one region.
  ```bash
  aws sso login --profile golden-images   # or: aws login
  export AWS_PROFILE=golden-images
  ```

Credentials stay in the owner's CLI session; nothing is written to this repo,
and Packer variables carry no secrets.

## Run

```bash
cd golden-image-factory
packer init packer/cloud
packer validate packer/cloud/ubuntu-azure.pkr.hcl      # must print "The configuration is valid."
packer build -var "subscription_id=$(az account show --query id -o tsv)" \
             -var "image_version=$(date -u +%Y%m%d).1" packer/cloud/ubuntu-azure.pkr.hcl

packer validate packer/cloud/ubuntu-aws.pkr.hcl
packer build -var region=ca-central-1 -var "image_version=$(date -u +%Y%m%d).1" \
             packer/cloud/ubuntu-aws.pkr.hcl
```

Variables: `subscription_id`, `resource_group` (default `rg-golden-images`),
`location` (`canadacentral`), `vm_size` (`Standard_B2s`) for Azure;
`region` (`ca-central-1`), `instance_type` (`t3.small`) for AWS;
`image_version` for both.

## Verify and clean up

1. Launch one VM/instance from the new image with your SSH key, then run the
   compliance check from this repo (expect `changed=0`):
   `ANSIBLE_CONFIG=ansible/ansible.cfg ansible-playbook -i '<ip>,' -u <admin> --check ansible/playbooks/linux-baseline.yml`
2. Delete the test VM/instance. Keep or delete the image:
   - Azure: `az image delete -g rg-golden-images -n ubuntu-base-<version-with-dashes>`
   - AWS: `aws ec2 deregister-image --image-id <ami>` and delete its snapshot.

## Cost note

A build runs a small VM (B2s / t3.small) for roughly 10–15 minutes plus image
storage; budget well under USD 1 per build. These are estimates, not measured,
because no live build has been run.
