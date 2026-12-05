# Design — Golden Image Factory (Packer + Ansible + PowerShell + Azure DevOps)

Status: design handed to grokbot 2026-12-05. Build order 3 of 3 (after Agent Control Plane, Batch & Stream Processing extension).
Repo home: platform-labs, new top-level project `golden-image-factory/`.

## Why

Gap source: BeyondTrust 359667 ideal-gaps (2026-12-05). The user confirmed he does NOT have: (2) Azure DevOps (AZDO) build pipelines, (3) PowerShell, (4) Ansible, (5) Packer — and directed that all four be woven into a side project. The four tools form one classic enterprise workflow — build a machine image with Packer, configure it with Ansible and PowerShell, orchestrate the whole thing as an Azure DevOps pipeline — so they ship as ONE project, not four toys.

Two older backlog items fold into this design instead of standing alone:

- **SAST + SCA in project CI** (Comrise 343005 ideal-gaps, 2026-11-29; confirmed-missing, build planned): becomes the security-scan stage of the AZDO pipeline (§4).
- **Host firewall rules via Ansible** (half of the MaintainX 343002 network-segmentation item, 2026-11-29): becomes part of the Linux baseline Ansible role (§2). The Kubernetes NetworkPolicy half of that item is NOT covered here and stays in the backlog.

Environment note: no cloud credentials are available to the builder. Images are built locally with Packer's QEMU builder on the build host (the same pattern the other platform-labs projects use: everything runs on the builder's own machine). Cloud builders (azure-arm, amazon-ebs) are included as complete, `packer validate`-clean templates with a runbook, but live cloud builds are gated on a user login session later — the EKS Operations Drill precedent. Never request or use the user's cloud credentials.

## Gap coverage (BeyondTrust 359667 + folded items → component)

| # | Gap | Component that covers it | Claimable artifact |
|---|---|---|---|
| 2 | Azure DevOps build pipelines | Multi-stage azure-pipelines.yml on a self-hosted AZDO agent (§4) | Pipeline YAML in repo + a run report exported from a full green pipeline run |
| 3 | PowerShell | Windows image provisioning scripts + a tested PowerShell automation module (§3) | Module + scripts in repo, Pester test report, PSScriptAnalyzer clean |
| 4 | Ansible | Image provisioning (Linux + Windows over WinRM) + standalone baseline roles (§2) | Roles in repo + idempotency report (second run: 0 changed) |
| 5 | Packer | HCL2 image builds for Ubuntu Server and Windows Server (§1) | Two bootable images + build logs + versioned image manifest |
| + | SAST + SCA in CI (Comrise 343005) | Semgrep + Trivy stage in the AZDO pipeline (§4) | Scan reports from a pipeline run, including one seeded vulnerable dependency that the gate catches |
| + | Host firewall as code via Ansible (MaintainX 343002, host half) | Firewall rules inside the Linux baseline role (§2) | Role code + a drift/compliance check report |

## Architecture

One pipeline produces versioned, tested machine images. Packer builds; Ansible and PowerShell configure; AZDO orchestrates; a compliance playbook verifies the result.

1. **Packer image builds (HCL2).** Two images, both built with the QEMU builder on the build host:
   - `ubuntu-base`: Ubuntu Server 24.04 LTS, unattended install (autoinstall), provisioned by Ansible (§2, linux-baseline role).
   - `windows-base`: Windows Server 2022, unattended install (Autounattend.xml), WinRM enabled for provisioning, configured by PowerShell scripts (§3) and the Ansible windows-baseline role over WinRM.
   Each build emits an image manifest entry (name, version = date + pipeline build number, checksum, builder, provisioner versions) appended to `images/manifest.json`. Templates must pass `packer fmt -check` and `packer validate`. Cloud variants (`azure-arm`, `amazon-ebs`) of the Ubuntu template ship as validate-clean templates plus a `CLOUD-BUILDS.md` runbook, clearly marked as not yet run live.
2. **Ansible configuration.** A `ansible/` tree with two roles:
   - `linux-baseline`: user/SSH hardening (key-only auth, sshd config), package baseline, timezone/locale, **host firewall rules as code** (nftables: default-deny inbound with explicit allows), audit logging. Variables documented per role.
   - `windows-baseline`: applied over WinRM — Windows Update policy, firewall profiles, service hardening baseline, audit policy.
   Both roles are used two ways: as Packer provisioners during image builds, and standalone against already-running hosts. Idempotency is a hard requirement and is demonstrated, not assumed (§ Acceptance).
3. **PowerShell.** Two deliverables:
   - Windows provisioning scripts used by the Packer windows build: post-install configuration, feature installation, cleanup/sysprep-style generalization steps, each script idempotent and logged.
   - `WinAutomation` module: a small, real PowerShell module (functions for service status/restart management, event-log collection, disk/space reporting) with a manifest, exported functions, and **Pester tests** that run cross-platform under pwsh in the pipeline. PSScriptAnalyzer runs clean on the whole project.
4. **Azure DevOps pipeline.** `azure-pipelines.yml`, run on a **self-hosted agent** installed on the build host (documented in `SELF-HOSTED-AGENT.md`; the agent registration token is the builder's own AZDO org — create a free Azure DevOps organization for this project, do not use any employer org). Stages:
   - `Validate`: packer fmt/validate, ansible-lint, PSScriptAnalyzer, Pester tests.
   - `SecurityScan`: Semgrep SAST over the repo + Trivy filesystem/dependency scan. The repo intentionally includes one seeded vulnerable dependency in a fixture so the gate demonstrably fires; the stage fails the build when it does, and the report shows both the failing fixture run and the clean main run.
   - `BuildImages`: Packer builds for both images (Windows build may run as its own job given build time).
   - `SmokeTest`: boot each freshly built image in QEMU; run the Ansible compliance playbook in check mode plus a Pester smoke suite against the booted Windows image; any drift or failed check fails the stage.
   - `Publish`: write the image manifest + a build report (`BUILD-REPORT.md`: versions, checksums, scan summaries, smoke-test results) as pipeline artifacts.
5. **Compliance / drift check.** The Ansible roles double as the compliance definition: running them in `--check --diff` mode against a booted image (or any target host) produces a drift report. One demonstration is required: manually change a covered setting on a booted image, re-run the check, and capture the drift being reported in `COMPLIANCE.md`.

## Build order

1. Repo skeleton, `packer fmt`/`validate` clean for the Ubuntu template; QEMU build of `ubuntu-base` green end to end with a hand-written shell provisioner first (prove the build path before Ansible).
2. Ansible linux-baseline role; switch the Ubuntu build's provisioner to Ansible; idempotency demonstrated on a booted image (two consecutive applies, second run 0 changed).
3. Windows build: Autounattend.xml + WinRM; QEMU build of `windows-base` green with PowerShell provisioning scripts.
4. Ansible windows-baseline role over WinRM applied during the Windows build; idempotency demonstrated the same way.
5. `WinAutomation` PowerShell module + Pester tests green under pwsh; PSScriptAnalyzer clean repo-wide.
6. AZDO: free organization + self-hosted agent on the build host; pipeline stages Validate → SecurityScan green; seeded-vulnerability fixture demonstrably fails the scan gate, main tree passes.
7. BuildImages + SmokeTest stages green in a single full pipeline run; Publish stage emits manifest + `BUILD-REPORT.md`.
8. Compliance demonstration (manual drift → check-mode report) captured in `COMPLIANCE.md`.
9. Cloud builder templates (azure-arm + amazon-ebs for Ubuntu) validate-clean + `CLOUD-BUILDS.md` runbook.

## Acceptance criteria (all must be evidenced, numbers reported)

- Both images build from a clean checkout via one documented command each, and via the pipeline; build logs retained.
- Ansible: for BOTH roles, a second consecutive apply against a booted image reports 0 changed; the reports are in the repo.
- PowerShell: Pester suite passes (test count reported); PSScriptAnalyzer reports 0 errors/warnings.
- AZDO: one full pipeline run green across all five stages, exported run summary in `BUILD-REPORT.md`; the seeded vulnerable fixture fails SecurityScan and the failure output is captured.
- Smoke tests: compliance playbook in check mode against freshly built images reports no drift; the manual-drift demonstration in `COMPLIANCE.md` shows drift detected.
- `images/manifest.json` contains versioned entries with checksums for both images from the pipeline run.
- Cloud templates pass `packer validate`; no live cloud build is claimed.

## CV framing (draft, finalize only from measured results)

"Golden Image Factory (side project) — Packer (HCL2) builds of Ubuntu Server and Windows Server images, configured with Ansible roles (Linux hardening and host-firewall rules as code; Windows baseline over WinRM) and PowerShell provisioning plus a Pester-tested automation module, all orchestrated by a multi-stage Azure DevOps pipeline with lint/test, Semgrep and Trivy security gates, QEMU smoke tests, and compliance drift checks; idempotency and scan-gate behavior demonstrated with run reports."

Rules: no "POC" wording in any user-visible name or doc title inside the project; side-project labeling stays honest; the builder reports final results only, with the evidence above. Numbers in the CV line get replaced by the measured ones from the build reports, never the targets.
