#!/usr/bin/env bash
# Validate stage: packer fmt/validate (all templates), ansible-lint
# (production profile), PSScriptAnalyzer (0 findings allowed), Pester unit tests.
# Reports: reports/validate/
set -uo pipefail
cd "$(dirname "$0")/.."
. scripts/env.sh
out=reports/validate; mkdir -p "$out" reports/tests
fail=0
step() { echo "== $1"; }
scripts/gen-build-secrets.sh >/dev/null

step "packer fmt -check"
packer fmt -check -diff -recursive packer > "$out/packer-fmt.txt" 2>&1 || fail=1
step "packer validate"
: > "$out/packer-validate.txt"
for t in packer/ubuntu packer/windows packer/cloud/ubuntu-azure.pkr.hcl packer/cloud/ubuntu-aws.pkr.hcl; do
  [[ -e "$t" ]] || { echo "missing $t" >> "$out/packer-validate.txt"; fail=1; continue; }
  packer init "$t" >/dev/null 2>&1
  # validate only: a placeholder satisfies the required sensitive variable; no build runs.
  if PKR_VAR_admin_password=validate-only packer validate "$t" >> "$out/packer-validate.txt" 2>&1; then
    echo "valid   $t" | tee -a "$out/packer-validate.txt"
  else echo "INVALID $t" | tee -a "$out/packer-validate.txt"; fail=1; fi
done

step "ansible-lint (production profile)"
(cd ansible && ansible-lint --profile production --nocolor roles playbooks) > "$out/ansible-lint.txt" 2>&1 || fail=1
tail -1 "$out/ansible-lint.txt"

step "PSScriptAnalyzer + Pester"
pwsh -NoProfile -Command '
  $ErrorActionPreference = "Stop"
  # Every PowerShell file of the project; third-party Ansible collections excluded.
  $targets = @(Get-ChildItem -Recurse -File -Include *.ps1, *.psm1, *.psd1 -Path . |
    Where-Object { $_.FullName -notmatch "[\\/](collections|\.secrets)[\\/]" })
  $a = @($targets | ForEach-Object { Invoke-ScriptAnalyzer -Path $_.FullName -Settings powershell/PSScriptAnalyzerSettings.psd1 })
  $a | Select-Object RuleName, Severity, ScriptName, Line, Message | ConvertTo-Json -Depth 3 | Set-Content reports/validate/psscriptanalyzer.json
  $files = $targets.Count
  $c = New-PesterConfiguration
  $c.Run.Path = "powershell/tests/WinAutomation.Tests.ps1"; $c.Run.PassThru = $true
  $c.TestResult.Enabled = $true; $c.TestResult.OutputFormat = "NUnitXml"; $c.TestResult.OutputPath = "reports/tests/pester-unit.xml"
  $c.Output.Verbosity = "Detailed"
  $r = Invoke-Pester -Configuration $c
  $s = [ordered]@{ pssa_findings = $a.Count; pssa_files = $files; pssa_version = (Get-Module PSScriptAnalyzer).Version.ToString()
                   pester_total = $r.TotalCount; pester_passed = $r.PassedCount; pester_failed = $r.FailedCount
                   pester_version = (Get-Module Pester).Version.ToString(); pwsh = $PSVersionTable.PSVersion.ToString() }
  $s | ConvertTo-Json | Set-Content reports/validate/powershell-summary.json
  "PSScriptAnalyzer: $($a.Count) finding(s) over $files file(s); Pester: $($r.PassedCount)/$($r.TotalCount) passed"
  if ($a.Count -gt 0 -or $r.FailedCount -gt 0) { exit 1 }
' > "$out/powershell.txt" 2>&1 || fail=1
tail -1 "$out/powershell.txt"
python3 - "$out" "$fail" <<'PY'
import json, sys, datetime
out, fail = sys.argv[1], int(sys.argv[2])
ps = json.load(open(f"{out}/powershell-summary.json")) if __import__("os").path.exists(f"{out}/powershell-summary.json") else {}
lint = open(f"{out}/ansible-lint.txt").read().strip().splitlines()[-1:] or [""]
json.dump({"stage": "Validate", "result": "fail" if fail else "pass",
           "packer_validate": open(f"{out}/packer-validate.txt").read().count("valid   "),
           "ansible_lint": lint[0], **ps,
           "at": datetime.datetime.now(datetime.timezone.utc).isoformat(timespec="seconds")},
          open(f"{out}/summary.json", "w"), indent=2)
PY
echo "Validate: $([[ $fail -eq 0 ]] && echo PASS || echo FAIL)"
exit $fail
