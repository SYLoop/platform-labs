#!/usr/bin/env bash
# Run a baseline role against a booted VM (or any host) and keep the output.
#   scripts/ansible-run.sh linux|windows apply|check <port> <report-file> [host]
# apply = normal run; check = --check --diff (compliance / drift report).
# Prints the PLAY RECAP and writes a JSON summary next to the report
# (<report>.json: ok/changed/failed/unreachable per host). In check mode the
# exit code is 3 when drift (changed > 0) is found, so a pipeline stage fails.
set -euo pipefail
cd "$(dirname "$0")/.."
os="${1:?linux|windows}"; mode="${2:?apply|check}"; port="${3:?port}"; report="${4:?report file}"; host="${5:-127.0.0.1}"
export ANSIBLE_CONFIG="$PWD/ansible/ansible.cfg" ANSIBLE_FORCE_COLOR=0 ANSIBLE_NOCOLOR=1
mkdir -p "$(dirname "$report")"
args=()
[[ "$mode" == check ]] && args+=(--check --diff)
if [[ "$os" == linux ]]; then
  inv="target ansible_host=$host ansible_port=$port ansible_user=packer ansible_ssh_private_key_file=$PWD/.secrets/build_ed25519 ansible_python_interpreter=/usr/bin/python3"
  playbook=ansible/playbooks/linux-baseline.yml
  extra=(-e '{"linux_baseline_admin_users": ["packer"]}')
else
  scripts/gen-build-secrets.sh >/dev/null
  scripts/windows-ansible-vars.sh
  inv="target ansible_host=$host ansible_port=$port ansible_user=Administrator ansible_connection=winrm ansible_winrm_transport=ntlm ansible_winrm_scheme=https ansible_winrm_server_cert_validation=ignore ansible_shell_type=cmd ansible_winrm_read_timeout_sec=900 ansible_winrm_operation_timeout_sec=880"
  playbook=ansible/playbooks/windows-baseline.yml
  extra=(-e "@$PWD/.secrets/windows-ansible.yml")
fi
invfile="$(mktemp)"; trap 'rm -f "$invfile"' EXIT
printf '[targets]\n%s\n' "$inv" > "$invfile"
start=$(date +%s)
set +e
ansible-playbook -i "$invfile" "${args[@]}" "${extra[@]}" "$playbook" > "$report" 2>&1
rc=$?
set -e
secs=$(( $(date +%s) - start ))
python3 - "$report" "$mode" "$rc" "$secs" "$os" <<'PY'
import json, re, sys
report, mode, rc, secs, os_ = sys.argv[1], sys.argv[2], int(sys.argv[3]), int(sys.argv[4]), sys.argv[5]
text = open(report).read()
recap = {}
for m in re.finditer(r"^(\S+)\s+:\s+ok=(\d+)\s+changed=(\d+)\s+unreachable=(\d+)\s+failed=(\d+)\s+skipped=(\d+)\s+rescued=(\d+)\s+ignored=(\d+)", text, re.M):
    recap[m.group(1)] = dict(zip(["ok", "changed", "unreachable", "failed", "skipped", "rescued", "ignored"], map(int, m.groups()[1:])))
changed_tasks = re.findall(r"^TASK \[([^\]]+)\][^\n]*\n(?:(?!^TASK ).*\n)*?^changed:", text, re.M)
summary = {"role": f"{os_}-baseline", "mode": mode, "exit_code": rc, "seconds": secs, "recap": recap,
           "changed_tasks": sorted(set(changed_tasks))}
json.dump(summary, open(report.rsplit(".", 1)[0] + ".json", "w"), indent=2)
print(json.dumps(summary))
PY
grep -A3 "^PLAY RECAP" "$report" || true
[[ $rc -eq 0 ]] || exit $rc
if [[ "$mode" == check ]] && grep -qE "changed=[1-9]" "$report"; then exit 3; fi
