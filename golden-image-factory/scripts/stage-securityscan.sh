#!/usr/bin/env bash
# SecurityScan stage: Semgrep SAST + Trivy filesystem/dependency scan.
#   scripts/stage-securityscan.sh main      the project tree, fixture excluded; must pass
#   scripts/stage-securityscan.sh fixture   the seeded vulnerable fixture only; must FAIL the gate
# Gate: any Semgrep finding of severity ERROR/WARNING, or any Trivy HIGH/CRITICAL
# vulnerability, secret or misconfiguration, fails the stage (exit 1).
# Reports: reports/security/<target>-{semgrep.json,semgrep.txt,trivy.json,trivy.txt,summary.json}
set -uo pipefail
cd "$(dirname "$0")/.."
target="${1:-main}"
out="reports/security"; mkdir -p "$out"
if [[ "$target" == fixture ]]; then
  scan_path="security/fixtures/vulnerable-app"; semgrep_extra=(--no-git-ignore --exclude-rule=none); trivy_skip=()
  sg_ignore_env=(SEMGREP_IGNORE_FILE=/dev/null)
else
  scan_path="."; semgrep_extra=(); trivy_skip=(--skip-dirs security/fixtures --skip-dirs .packer-output --skip-dirs ansible/collections --skip-dirs reports --skip-dirs iso)
  sg_ignore_env=()
fi
echo "== Semgrep ($target: $scan_path)"
# A temporary empty .semgrepignore lets the fixture be scanned on its own.
if [[ "$target" == fixture ]]; then mv .semgrepignore .semgrepignore.main; trap 'mv .semgrepignore.main .semgrepignore' EXIT; fi
semgrep scan --metrics=off --quiet --config p/ci --config p/secrets --config security/semgrep/rules.yml \
  --severity ERROR --severity WARNING --json --output "$out/${target}-semgrep.json" "$scan_path"
semgrep_rc=$?
python3 - "$out/${target}-semgrep.json" > "$out/${target}-semgrep.txt" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
res = d.get("results", [])
print(f"semgrep: {len(res)} finding(s), {len(d.get('paths', {}).get('scanned', []))} file(s) scanned, {len(d.get('errors', []))} error(s)")
for r in res:
    print(f"  {r['extra']['severity']:8} {r['check_id']}  {r['path']}:{r['start']['line']}  {r['extra']['message'][:110]}")
PY
cat "$out/${target}-semgrep.txt"
semgrep_findings=$(python3 -c "import json;print(len(json.load(open('$out/${target}-semgrep.json'))['results']))")

echo "== Trivy fs ($target: $scan_path)"
trivy fs --quiet --scanners vuln,secret,misconfig --severity HIGH,CRITICAL "${trivy_skip[@]}" \
  --format json --output "$out/${target}-trivy.json" "$scan_path"
trivy_rc=$?
python3 - "$out/${target}-trivy.json" > "$out/${target}-trivy.txt" <<'PY'
import json, sys
d = json.load(open(sys.argv[1]))
n = 0
for r in d.get("Results") or []:
    for v in r.get("Vulnerabilities") or []:
        n += 1; print(f"  {v['Severity']:8} {v['VulnerabilityID']:16} {v['PkgName']} {v['InstalledVersion']} -> fixed {v.get('FixedVersion','-')}  ({r['Target']})")
    for s in r.get("Secrets") or []:
        n += 1; print(f"  {s['Severity']:8} secret {s['RuleID']}  {r['Target']}:{s.get('StartLine')}")
    for m in r.get("Misconfigurations") or []:
        if m.get("Status") == "FAIL":
            n += 1; print(f"  {m['Severity']:8} {m['ID']} {m['Title']}  ({r['Target']})")
print(f"trivy: {n} HIGH/CRITICAL finding(s)")
PY
cat "$out/${target}-trivy.txt"
trivy_findings=$(tail -1 "$out/${target}-trivy.txt" | grep -oE '[0-9]+' | head -1)

gate=pass
[[ "$semgrep_findings" -gt 0 || "${trivy_findings:-0}" -gt 0 || $semgrep_rc -gt 1 || $trivy_rc -ne 0 ]] && gate=fail
python3 - "$out/${target}-summary.json" "$target" "$semgrep_findings" "${trivy_findings:-0}" "$gate" "$(semgrep --version)" "$(trivy --version | head -1 | awk '{print $2}')" <<'PY'
import json, sys, datetime
p, target, sf, tf, gate, sv, tv = sys.argv[1:]
json.dump({"target": target, "semgrep_findings": int(sf), "trivy_high_critical": int(tf), "gate": gate,
           "semgrep_version": sv, "trivy_version": tv,
           "scanned_at": datetime.datetime.now(datetime.timezone.utc).isoformat(timespec="seconds")},
          open(p, "w"), indent=2)
PY
echo "SecurityScan gate ($target): ${gate^^} (semgrep ${semgrep_findings}, trivy HIGH/CRITICAL ${trivy_findings:-0})"
[[ "$gate" == pass ]]
