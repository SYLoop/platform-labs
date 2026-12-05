# Compliance and drift detection

*Golden Image Factory, a side project.* The Ansible baseline roles are the compliance definition. Run with `--check --diff` against a booted image or any host, they report every covered setting that differs from the baseline, without changing anything. `scripts/ansible-run.sh … check` exits **3** when drift is found, so a pipeline stage fails on it.

The demonstration is `scripts/drift-demo.sh ubuntu|windows`:

1. Boot the newest image from `images/manifest.json` on a throwaway overlay, then run check mode: expect 0 changed.
2. Change covered settings by hand, the way an admin might while debugging.
3. Run check mode again: the drift must be reported (exit 3).
4. A normal apply remediates it.
5. Run check mode again: 0 changed.

Images: `ubuntu-base 20261205.local0756` and `windows-base 20261205.local0828` (Windows Server 2022 Core).

## Manual changes

| Image | Change | Covered by |
|---|---|---|
| Ubuntu | sshd drop-in `60-temp-debug.conf` with `PasswordAuthentication yes` | ssh: password-auth drop-ins removed |
| Ubuntu | `nft add rule inet filter input tcp dport 8080 accept` | firewall: live ruleset must match the managed config |
| Ubuntu | `sysctl -w net.ipv4.conf.all.accept_redirects=1` | sysctl: running kernel values must match |
| Windows | RemoteRegistry set to Automatic and started | services: unneeded services disabled and stopped |
| Windows | Public firewall profile `DefaultInboundAction Allow` | firewall: default-deny inbound |
| Windows | `LanmanServer\Parameters\SMB1 = 1` | protocols: SMBv1 off, signing required |

Evidence of each change is in `reports/compliance/<image>-1-manual-change.txt`.

## Results

| Image | Step | Mode | ok | changed | failed | seconds | Report |
|---|---|---|---|---|---|---|---|
| ubuntu | 1. Check mode on the fresh image | check | 25 | **0** | 0 | 13 | [`ubuntu-0-baseline-check.txt`](reports/compliance/ubuntu-0-baseline-check.txt) |
| ubuntu | 3. Check mode after the manual changes | check | 29 | **4** | 0 | 13 | [`ubuntu-2-drift-check.txt`](reports/compliance/ubuntu-2-drift-check.txt) |
| ubuntu | 4. Normal apply (remediation) | apply | 31 | **6** | 0 | 24 | [`ubuntu-3-remediate.txt`](reports/compliance/ubuntu-3-remediate.txt) |
| ubuntu | 5. Check mode again | check | 25 | **0** | 0 | 13 | [`ubuntu-4-recheck.txt`](reports/compliance/ubuntu-4-recheck.txt) |
| windows | 1. Check mode on the fresh image | check | 16 | **0** | 0 | 218 | [`windows-0-baseline-check.txt`](reports/compliance/windows-0-baseline-check.txt) |
| windows | 3. Check mode after the manual changes | check | 16 | **3** | 0 | 213 | [`windows-2-drift-check.txt`](reports/compliance/windows-2-drift-check.txt) |
| windows | 4. Normal apply (remediation) | apply | 16 | **3** | 0 | 204 | [`windows-3-remediate.txt`](reports/compliance/windows-3-remediate.txt) |
| windows | 5. Check mode again | check | 16 | **0** | 0 | 201 | [`windows-4-recheck.txt`](reports/compliance/windows-4-recheck.txt) |

### Drift reported (step 3)

**ubuntu** (check exit 3):
- `linux-baseline : Apply a changed ruleset now`
- `linux-baseline : Live firewall ruleset matches the managed config`
- `linux-baseline : Password-auth drop-ins are removed`
- `linux-baseline : Running kernel settings match the baseline`

**windows** (check exit 3):
- `windows-baseline : Firewall profiles are on with default-deny inbound`
- `windows-baseline : SMBv1 server protocol is off and signing is required`
- `windows-baseline : Unneeded services are disabled and stopped`

The Ubuntu remediation's 6 changed are 3 tasks (password-auth drop-in removed, live ruleset reconciled, kernel settings) plus the 3 handlers they notify (`Restart sshd`, `Reload nftables`, `Apply sysctl`); see `ubuntu-3-remediate.txt`.

## Same check in the pipeline

`scripts/stage-smoketest.sh` runs the same check mode against each freshly built image. Results for the published images:

- Ubuntu 20261205.local0756: check on the booted image ok=25 changed=0 (`reports/idempotency/linux-image-20261205.local0756-check-booted.txt`).
- Windows 20261205.local0828: check on the booted image ok=16 changed=0 (`reports/idempotency/windows-image-20261205.local0828-check-booted.txt`).
- Pipeline run `local12050934`: Ubuntu 20261205.local12050934 ok=25 changed=0 (`reports/smoke/ubuntu-base-20261205.local12050934-compliance-check.txt`); Windows 20261205.local12050934 ok=16 changed=0 (`reports/smoke/windows-base-20261205.local12050934-compliance-check.txt`).

## Limits

- Check mode only sees what the roles cover. Settings outside the roles (installed software, local users, scheduled tasks) are not compliance-checked.
- A Windows check takes about 3.5 minutes over WinRM, against about 13 s for Ubuntu over SSH.
