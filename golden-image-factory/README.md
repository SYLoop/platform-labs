# Golden Image Factory

*A side project.* An image pipeline on Packer, Ansible and PowerShell. It builds
hardened **Ubuntu Server 24.04** and **Windows Server 2022** images on local
QEMU/KVM, gates them on security scans, boots them for smoke and compliance
tests, and publishes a versioned, checksummed manifest. The same Ansible roles
serve as the compliance definition: run in check mode against any host, they
produce a drift report.

Design: [`docs/design-golden-image-factory.md`](../docs/design-golden-image-factory.md).

## One command per image

```bash
cd golden-image-factory
scripts/build-image.sh ubuntu      # Packer + linux-baseline  -> qcow2 + manifest entry
scripts/build-image.sh windows     # Packer + PowerShell + windows-baseline over WinRM
scripts/pipeline-local.sh          # Validate -> SecurityScan -> BuildImages -> SmokeTest -> Publish
```

| Task | Command |
|---|---|
| Lint, validate, unit tests | `scripts/stage-validate.sh` |
| Security gate (main tree / seeded fixture) | `scripts/stage-securityscan.sh main` / `fixture` |
| Boot + compliance check + smoke | `scripts/stage-smoketest.sh ubuntu\|windows\|all` |
| Manifest + `BUILD-REPORT.md` | `scripts/stage-publish.sh` |
| Role against a running host | `scripts/ansible-run.sh linux\|windows apply\|check <port> <report>` |
| Drift demonstration | `scripts/drift-demo.sh ubuntu\|windows` |
| Boot a built image (throwaway overlay) | `scripts/vm.sh start <name> <qcow2> ssh\|winrm` |

Prerequisites: Packer ≥ 1.11, QEMU with KVM, OVMF, swtpm, xorriso, Python 3 with
`ansible-core`, `ansible-lint`, `semgrep`, `pywinrm`; Trivy; PowerShell 7 with
Pester 5+ and PSScriptAnalyzer. ISOs go in `iso/` (gitignored): the Ubuntu
24.04 live-server ISO and the Windows Server 2022 evaluation ISO. Build output
goes to `$GIF_OUTPUT_ROOT` (default `~/golden-image-output`), outside the tree,
so the scanners never walk multi-GB images.

## Layout

```
packer/ubuntu|windows   QEMU templates (autoinstall cidata / Autounattend)
packer/cloud            azure-arm + amazon-ebs, validate-clean only (CLOUD-BUILDS.md)
ansible/roles           linux-baseline, windows-baseline
powershell/             provisioning scripts, WinAutomation module, Pester tests
security/               Semgrep rules + seeded vulnerable fixture
scripts/                build, VM, stage and report helpers
images/manifest.json    one entry per build (version, sha256, sizes, tool versions)
reports/                every number quoted below
azure-pipelines.yml     5-stage pipeline for a self-hosted agent (SELF-HOSTED-AGENT.md)
```

## Measured results

All from files under [`reports/`](reports/). The box has 8 vCPU and 15 GB RAM,
with KVM.

| | Ubuntu 24.04 (`20261205.local0756`) | Windows Server 2022 Core (`20261205.local0828`) |
|---|---|---|
| Build time | 495 s | 988 s |
| Image (qcow2 / virtual) | 1.47 GB / 12 GiB | 3.39 GB / 32 GiB |
| Role apply during build | 18 changed | 12 changed |
| **Second apply, booted image** | **0 changed** | **0 changed** |
| Check mode, booted image | 0 changed | 0 changed |
| Smoke | SSH key-only, inbound probe dropped | Pester smoke 16/16 |

Full local pipeline run `local12050934` (`scripts/pipeline-local.sh`, summary in
[`reports/pipeline/local12050934/summary.json`](reports/pipeline/local12050934/summary.json),
rendered in [`BUILD-REPORT.md`](BUILD-REPORT.md)): Validate 16 s, SecurityScan
5 s, BuildImages 1473 s (Ubuntu 490 s, 1.47 GB / 12 GiB; Windows 973 s,
3.38 GB / 32 GiB), SmokeTest 377 s (check mode 0 changed on both images,
Pester smoke 16/16), Publish. All five stages succeeded; SmokeTest needed a
second attempt (see negative results).

- Validate: 4 Packer templates valid and `fmt`-clean, ansible-lint
  (production profile) 0, PSScriptAnalyzer 0 findings, Pester unit 28/28.
- SecurityScan: the main tree passes (Semgrep 0, Trivy 0). The seeded fixture
  fails the gate (Semgrep 1 unsafe `yaml.load`; Trivy CVE-2020-14343 CRITICAL,
  CVE-2018-18074 HIGH).
- Compliance drift detected and remediated on both images:
  [`COMPLIANCE.md`](COMPLIANCE.md).

## Role variables

**linux-baseline** (`ansible/roles/linux-baseline/defaults/main.yml`)

| Variable | Default | Purpose |
|---|---|---|
| `linux_baseline_timezone` / `_locale` | `UTC` / `en_US.UTF-8` | time and locale |
| `linux_baseline_packages` / `_absent_packages` | list | required / removed packages |
| `linux_baseline_admin_users` | `[]` | users added to the SSH allow group |
| `linux_baseline_ssh_allow_group` | `ssh-users` | `AllowGroups` |
| `linux_baseline_ssh_port`, `_max_auth_tries`, `_client_alive_*` | 22, 3, 300/2 | sshd hardening (key-only, no root) |
| `linux_baseline_firewall_allowed_tcp` / `_udp` | `[{port: 22, comment: ssh}]` / `[]` | nftables default-deny allows |
| `linux_baseline_firewall_allowed_sources` | `[]` | restrict allows to CIDRs |
| `linux_baseline_firewall_allow_icmp`, `_log_drops` | true, true | |
| `linux_baseline_audit_watch_paths`, `_audit_log_exec_as_root` | list, true | auditd rules |
| `linux_baseline_sysctl` | dict | kernel settings (also checked live) |

**windows-baseline** (`ansible/roles/windows-baseline/defaults/main.yml`)

| Variable | Default | Purpose |
|---|---|---|
| `windows_baseline_wu_*` | 4 / daily / 03:00 | Windows Update policy |
| `windows_baseline_firewall_profiles`, `_inbound`, `_outbound` | all / block / allow | firewall default-deny |
| `windows_baseline_winrm_https_port`, `_disable_winrm_http_rule` | 5986, true | WinRM over HTTPS only |
| `windows_baseline_disabled_services` / `_running_services` | lists | service states (absent services skipped) |
| `windows_baseline_disable_smb1`, `_require_smb_signing` | true, true | SMB |
| `windows_baseline_disabled_tls_protocols` | TLS 1.0, 1.1, SSL 3.0 | SCHANNEL |
| `windows_baseline_disable_llmnr` | true | |
| `windows_baseline_min_password_length`, `_lockout_*` | 14, 5 / 15 min | account policy |
| `windows_baseline_audit_policy` | dict | advanced audit policy |

## Secrets

There are none in git. `scripts/gen-build-secrets.sh` generates the Windows
admin/WinRM password and an Ubuntu build SSH key into `.secrets/`
(gitignored) on each machine. The password reaches Packer only through an
exported `PKR_VAR_admin_password`, never on a command line, and Packer masks it
in logs.

## Decisions beyond the design doc

- Windows Server 2022 **Core** (evaluation ISO), reached over WinRM with HTTPS
  and NTLM only; Basic auth and unencrypted traffic are off.
- Ubuntu images have no password: key-only, with a build-time key.
- Sysprep is opt-in (`03-generalize.ps1`), so the local smoke test can reuse the
  build account.
- The Windows VM uses an IDE disk and an e1000 NIC, so no virtio drivers are
  injected.
- The roles check live state, not just config files: the nftables ruleset and
  sysctl values.
- Ansible on WinRM needs `ansible_shell_type=cmd` with ansible-core 2.22.
- GitHub Actions runs only the stages that don't need KVM (Validate and both
  SecurityScan modes). Image builds run on the self-hosted agent or locally.

## Negative results (kept as evidence in `reports/builds/`)

- Windows build `0705`: the box ran out of memory with other stacks running
  (`…-FAILED-oom.log`).
- Windows `0751`: a forced `ansible_port` broke the WinRM connection
  (`…-FAILED-ansible-port.log`).
- Windows `0800`: ansible-core 2.22 refused the `powershell` shell type over
  WinRM (`…-FAILED-shell-type.log`).
- Windows `0809`: `win_service` can't open `mpssvc` for configuration even
  as Administrator (`…-FAILED-mpssvc.log`). The role now touches only
  services that are out of state.
- Before the fix, two `win_powershell` tasks always reported changed (2 changed
  on a second apply:
  `reports/idempotency/windows-debug-vm-apply-before-changed-fix.*`).
- Ubuntu `local0656`: a second apply on the booted image changed 1 task
  (locale; `/etc/default/locale` is a symlink on 24.04). Fixed in `local0756`.
- Ubuntu `local0708`: aborted by hand during the same out-of-memory episode
  (`…-ABORTED.log`).
- The committed Ubuntu `local0756` build log was once truncated by an in-place
  `sed`; it was restored from the full log in `8a8c134`, and
  `build-image.sh` now strips colour codes in the pipe instead.
- Pipeline `local12050934`, SmokeTest attempt 1: the Windows Pester run hit
  Ansible's default 30 s WinRM read timeout while the k3s and RTDP stacks were
  running (`reports/pipeline/local12050934/SmokeTest-attempt1.log`). The
  WinRM read/operation timeouts are now 900/880 s (`a817f46`); the stage was
  rerun alone against the same images and passed.
- The first security scan hung while walking qcow2 images inside the tree, so
  build output moved outside it.
