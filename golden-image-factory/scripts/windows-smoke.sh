#!/usr/bin/env bash
# Pester smoke suite inside a booted windows-base VM:
#   scripts/windows-smoke.sh <winrm port> <report prefix>
# Bundles Pester 5.7.1 (saved from the PowerShell Gallery once into
# $GIF_OUTPUT_ROOT/psmodules), WinAutomation and the suite into one zip, runs it
# via ansible/playbooks/windows-smoke.yml, writes <prefix>.xml (NUnit),
# <prefix>.txt and <prefix>.json.
set -uo pipefail
cd "$(dirname "$0")/.."
. scripts/env.sh
port="${1:?port}"; prefix="${2:?report prefix}"
mods="$GIF_OUTPUT_ROOT/psmodules"; bundle="$GIF_OUTPUT_ROOT/smoke-bundle"
if [[ ! -d "$mods/Pester/5.7.1" ]]; then
  pwsh -NoProfile -c "New-Item -ItemType Directory -Force '$mods' | Out-Null; Save-Module -Name Pester -RequiredVersion 5.7.1 -Path '$mods' -Repository PSGallery"
fi
rm -rf "$bundle" && mkdir -p "$bundle"
cp -r "$mods/Pester/5.7.1" "$bundle/Pester"
cp -r powershell/WinAutomation "$bundle/WinAutomation"
cp powershell/tests/smoke/WindowsImage.Smoke.Tests.ps1 "$bundle/"
rm -f "$bundle.zip"; (cd "$bundle" && python3 -c "import shutil;shutil.make_archive('$bundle','zip','.')")
scripts/windows-ansible-vars.sh
mkdir -p "$(dirname "$prefix")"
export ANSIBLE_CONFIG="$PWD/ansible/ansible.cfg" ANSIBLE_NOCOLOR=1
inv="$(mktemp)"; trap 'rm -f "$inv"' EXIT
printf '[targets]\ntarget ansible_host=127.0.0.1 ansible_port=%s ansible_user=Administrator ansible_connection=winrm ansible_winrm_transport=ntlm ansible_winrm_scheme=https ansible_winrm_server_cert_validation=ignore ansible_shell_type=cmd ansible_winrm_read_timeout_sec=900 ansible_winrm_operation_timeout_sec=880\n' "$port" > "$inv"
ansible-playbook -i "$inv" -e "@$PWD/.secrets/windows-ansible.yml" \
  -e "smoke_bundle_zip=$bundle.zip" -e "smoke_result_dest=$PWD/$prefix.xml" \
  ansible/playbooks/windows-smoke.yml > "$prefix.txt" 2>&1
rc=$?
python3 - "$prefix.xml" "$prefix.json" "$rc" <<'PY'
import json, sys, os, xml.etree.ElementTree as ET
x, j, rc = sys.argv[1], sys.argv[2], int(sys.argv[3])
d = {"exit_code": rc}
if os.path.exists(x):
    r = ET.parse(x).getroot()
    d.update(total=int(r.get("total", 0)), failures=int(r.get("failures", 0)), errors=int(r.get("errors", 0)),
             not_run=int(r.get("not-run", 0)), cases=[(c.get("name"), c.get("result")) for c in r.iter("test-case")])
json.dump(d, open(j, "w"), indent=2); print(json.dumps({k: v for k, v in d.items() if k != "cases"}))
PY
exit $rc
