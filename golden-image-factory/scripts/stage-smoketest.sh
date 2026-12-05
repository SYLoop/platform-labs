#!/usr/bin/env bash
# SmokeTest stage: boot the newest image of each kind in QEMU (throwaway
# overlay) and run the compliance playbook in --check --diff mode; any drift or
# failed check fails the stage. Linux also gets the effect checks
# (scripts/linux-verify.sh); Windows gets the Pester smoke suite in the VM.
#   scripts/stage-smoketest.sh ubuntu|windows|all
# Reports: reports/smoke/
set -uo pipefail
cd "$(dirname "$0")/.."
. scripts/env.sh
which="${1:-all}"; out=reports/smoke; mkdir -p "$out"
latest() { python3 -c "
import json,sys
e=[i for i in json.load(open('images/manifest.json'))['images'] if i['name']=='$1']
print(e[-1]['version'] if e else '')"; }
rc_all=0
smoke_one() {
  local image="$1" kind os version path vm port start
  [[ "$image" == ubuntu ]] && { kind=ssh; os=linux; } || { kind=winrm; os=windows; }
  version="$(latest "${image}-base")"
  [[ -n "$version" ]] || { echo "no ${image}-base in images/manifest.json"; return 1; }
  path="${GIF_OUTPUT_ROOT}/${image}-base-${version}/${image}-base-${version}.qcow2"
  [[ -f "$path" ]] || { echo "image file missing: $path"; return 1; }
  vm="smoke-${image}"; scripts/vm.sh stop "$vm" >/dev/null 2>&1
  start=$(date +%s)
  port="$(scripts/vm.sh start "$vm" "$path" "$kind")"
  echo "== ${image}-base ${version}: booted on port ${port}, waiting for ${kind}"
  local up=0
  for _ in $(seq 1 120); do
    if [[ "$kind" == ssh ]]; then
      ssh -q -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=3 \
        -i .secrets/build_ed25519 -p "$port" packer@127.0.0.1 true && { up=1; break; }
    else
      curl -sk -m 3 -o /dev/null "https://127.0.0.1:${port}/wsman" && { up=1; break; }
    fi
    sleep 5
  done
  local boot_s=$(( $(date +%s) - start ))
  local check_rc=99 extra_rc=99
  if [[ $up -eq 1 ]]; then
    [[ "$kind" == winrm ]] && sleep 20   # let services settle after first answer
    scripts/ansible-run.sh "$os" check "$port" "$out/${image}-base-${version}-compliance-check.txt" | tail -3
    check_rc=${PIPESTATUS[0]}
    if [[ "$os" == linux ]]; then
      scripts/linux-verify.sh "$vm" > "$out/${image}-base-${version}-effect.txt" 2>&1
      grep -q "Permission denied (publickey)" "$out/${image}-base-${version}-effect.txt" &&
        grep -q "from outside (host -> guest:8080): 000" "$out/${image}-base-${version}-effect.txt"
      extra_rc=$?
    else
      scripts/windows-smoke.sh "$port" "$out/${image}-base-${version}-pester-smoke" ; extra_rc=$?
    fi
  else
    echo "${image}-base did not answer on ${kind} within 10 minutes"
  fi
  scripts/vm.sh stop "$vm" >/dev/null 2>&1
  python3 - "$out/${image}-base-summary.json" "$image" "$version" "$up" "$boot_s" "$check_rc" "$extra_rc" "$out" <<'PY'
import json, sys, os, datetime
p, image, version, up, boot_s, check_rc, extra_rc, out = sys.argv[1:]
cj = f"{out}/{image}-base-{version}-compliance-check.json"
check = json.load(open(cj)) if os.path.exists(cj) else {}
recap = next(iter(check.get("recap", {}).values()), {})
d = {"image": f"{image}-base", "version": version, "booted": up == "1", "seconds_to_reachable": int(boot_s),
     "compliance_check": {"exit_code": int(check_rc), "ok": recap.get("ok"), "changed (drift)": recap.get("changed"),
                          "failed": recap.get("failed"), "drifted_tasks": check.get("changed_tasks")},
     "extra_checks": "pass" if extra_rc == "0" else "fail",
     "result": "pass" if up == "1" and check_rc == "0" and extra_rc == "0" else "fail",
     "at": datetime.datetime.now(datetime.timezone.utc).isoformat(timespec="seconds")}
sm = f"{out}/{image}-base-{version}-pester-smoke.json"
if os.path.exists(sm): d["pester_smoke"] = json.load(open(sm))
json.dump(d, open(p, "w"), indent=2); print(json.dumps(d))
PY
  [[ $up -eq 1 && $check_rc -eq 0 && $extra_rc -eq 0 ]]
}
for i in ubuntu windows; do
  [[ "$which" == all || "$which" == "$i" ]] || continue
  smoke_one "$i" || rc_all=1
done
echo "SmokeTest: $([[ $rc_all -eq 0 ]] && echo PASS || echo FAIL)"
exit $rc_all
