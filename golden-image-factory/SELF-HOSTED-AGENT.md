# Self-hosted Azure DevOps agent

The pipeline (`azure-pipelines.yml`) runs on a self-hosted agent on the build
host, because it needs KVM for the QEMU builds. Microsoft-hosted agents have
no nested virtualization.

## Status: blocked on the organization

The Azure DevOps organization does not exist yet. It must be a **free
organization created for this project under Yan's own Microsoft account,
never an employer organization**. Creating it needs his Microsoft sign-in, so
the builder has not signed up for anything and holds no Azure DevOps token.

Until then, every stage runs locally with the same scripts:
`scripts/pipeline-local.sh`. See `BUILD-REPORT.md` and `reports/pipeline/`.

## What is needed (one-time, by the account owner)

1. **Organization**: create a free one at <https://dev.azure.com> (sign in with
   the personal Microsoft account), for example `https://dev.azure.com/<org>`.
2. **Project**: `golden-image-factory` (private is fine).
3. **Agent pool**: Organization settings → Agent pools → Add pool →
   *Self-hosted*, name `GoldenImageFactory`, grant access to all pipelines in
   the project.
4. **Registration credential**, either of:
   - a **PAT** with scope **Agent Pools (Read & manage)** only, short expiry
     (7 days is enough), used once by `config.sh` below and then revoked; or
   - a one-time registration through the "New agent" dialog of the pool.
5. **Pipeline source**: Project settings → Service connections → New →
   *GitHub* (OAuth or GitHub App, scoped to `yansigit/platform-labs`), then
   Pipelines → New pipeline → GitHub → `yansigit/platform-labs` → existing YAML
   `golden-image-factory/azure-pipelines.yml`.

Hand the organization URL and the PAT to the builder through a secret channel
(never chat or git). The PAT is only typed into `config.sh`; it is not stored
in the repository or in pipeline variables.

## Installing the agent on the build host

```bash
# as the build user (member of the group that owns /dev/kvm). Agent v5.282.0 was the
# latest release on 2026-12-05; the pool's "New agent" dialog shows the current link.
mkdir -p ~/azagent && cd ~/azagent
curl -fsSLO https://download.agent.dev.azure.com/agent/5.282.0/vsts-agent-linux-x64-5.282.0.tar.gz
tar xzf vsts-agent-linux-x64-5.282.0.tar.gz
./config.sh --unattended \
  --url https://dev.azure.com/<org> \
  --auth pat --token "$AZDO_AGENT_PAT" \
  --pool GoldenImageFactory --agent "$(hostname)-gif" \
  --work _work --replace --acceptTeeEula
sudo ./svc.sh install "$USER" && sudo ./svc.sh start
unset AZDO_AGENT_PAT
```

Then add the **capabilities** the pipeline demands (pool → agent →
Capabilities → user-defined): `kvm=true`, `packer=1.16.3`.

## Tools the agent needs

| Tool | Version used | Install |
|---|---|---|
| QEMU/KVM, OVMF, xorriso | qemu 10.0 (Debian 13) | `apt-get install qemu-system-x86 qemu-utils xorriso ovmf` |
| Packer | 1.16.3 | HashiCorp release zip, checksum-verified, in `~/.local/bin` |
| Ansible | ansible-core 2.22, ansible-lint 26.11, pywinrm | venv at `/opt/golden-image-factory/venv` |
| PowerShell | pwsh 7.7, Pester 6.2, PSScriptAnalyzer 1.25 | release tarball + `Install-Module` |
| Semgrep / Trivy | 1.188 / 0.76 | venv / release binary |

The agent user must be in the group that owns `/dev/kvm`.

## Secrets on the agent

- No cloud credentials, ever. The azure-arm and amazon-ebs templates are only
  validated.
- Build secrets (the SSH key for ubuntu-base and the Windows Administrator /
  WinRM password) are generated per build by `scripts/gen-build-secrets.sh`
  into `golden-image-factory/.secrets/` (gitignored, mode 0600). They are never
  pipeline variables and never printed: Packer marks the password sensitive,
  and Ansible reads it from an extra-vars file.
