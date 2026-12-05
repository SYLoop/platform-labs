#!/usr/bin/env bash
# Compliance / drift demonstration (COMPLIANCE.md):
#   scripts/drift-demo.sh ubuntu|windows
# 1. boot the newest image, check mode -> expect no drift
# 2. change covered settings by hand
# 3. check mode again -> the drift must be reported (exit 3)
# 4. normal apply remediates; check mode -> no drift again
# Reports: reports/compliance/<image>-{0-baseline,1-manual-change,2-drift-check,3-remediate,4-recheck}.*
set -uo pipefail
cd "$(dirname "$0")/.."
. scripts/env.sh
image="${1:?ubuntu|windows}"; out=reports/compliance; mkdir -p "$out"
version="$(python3 -c "
import json;e=[i for i in json.load(open('images/manifest.json'))['images'] if i['name']=='${image}-base'];print(e[-1]['version'])")"
path="${GIF_OUTPUT_ROOT}/${image}-base-${version}/${image}-base-${version}.qcow2"
vm="drift-${image}"; scripts/vm.sh stop "$vm" >/dev/null 2>&1
if [[ "$image" == ubuntu ]]; then os=linux; kind=ssh; else os=windows; kind=winrm; fi
port="$(scripts/vm.sh start "$vm" "$path" "$kind")"
for _ in $(seq 1 120); do
  if [[ $kind == ssh ]]; then ssh -q -o BatchMode=yes -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o ConnectTimeout=3 -i .secrets/build_ed25519 -p "$port" packer@127.0.0.1 true && break
  else curl -sk -m 3 -o /dev/null "https://127.0.0.1:${port}/wsman" && break; fi
  sleep 5
done
[[ $kind == winrm ]] && sleep 20
echo "image ${image}-base ${version}" > "$out/${image}-image.txt"
scripts/ansible-run.sh "$os" check "$port" "$out/${image}-0-baseline-check.txt" | head -1; echo "baseline check exit ${PIPESTATUS[0]}"

echo "== manual changes"
if [[ $os == linux ]]; then
  S="ssh -q -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -i .secrets/build_ed25519 -p $port packer@127.0.0.1"
  $S 'set -x
      echo "PasswordAuthentication yes" | sudo tee /etc/ssh/sshd_config.d/60-temp-debug.conf
      sudo nft add rule inet filter input tcp dport 8080 accept comment \"temp-debug\"
      sudo sysctl -w net.ipv4.conf.all.accept_redirects=1' > "$out/${image}-1-manual-change.txt" 2>&1
else
  scripts/windows-ansible-vars.sh
  inv="$(mktemp)"; printf '[t]\nt ansible_host=127.0.0.1 ansible_port=%s ansible_user=Administrator ansible_connection=winrm ansible_winrm_transport=ntlm ansible_winrm_scheme=https ansible_winrm_server_cert_validation=ignore ansible_shell_type=cmd ansible_winrm_read_timeout_sec=900 ansible_winrm_operation_timeout_sec=880\n' "$port" > "$inv"
  ANSIBLE_CONFIG="$PWD/ansible/ansible.cfg" ANSIBLE_NOCOLOR=1 ansible t -i "$inv" -e "@$PWD/.secrets/windows-ansible.yml" -m ansible.windows.win_powershell -a "script='
    Set-Service -Name RemoteRegistry -StartupType Automatic; Start-Service -Name RemoteRegistry
    Set-NetFirewallProfile -Profile Public -DefaultInboundAction Allow
    Set-ItemProperty -Path HKLM:\SYSTEM\CurrentControlSet\Services\LanmanServer\Parameters -Name SMB1 -Value 1
    \"RemoteRegistry=\$((Get-Service RemoteRegistry).StartType)/\$((Get-Service RemoteRegistry).Status); PublicInbound=\$((Get-NetFirewallProfile -Profile Public).DefaultInboundAction); SMB1=\$((Get-ItemProperty HKLM:\SYSTEM\CurrentControlSet\Services\LanmanServer\Parameters).SMB1)\"'" > "$out/${image}-1-manual-change.txt" 2>&1
  rm -f "$inv"
fi
cat "$out/${image}-1-manual-change.txt" | tail -8

scripts/ansible-run.sh "$os" check "$port" "$out/${image}-2-drift-check.txt" | head -1; drift_rc=${PIPESTATUS[0]}
echo "drift check exit ${drift_rc} (3 = drift found)"
scripts/ansible-run.sh "$os" apply "$port" "$out/${image}-3-remediate.txt" | head -1
scripts/ansible-run.sh "$os" check "$port" "$out/${image}-4-recheck.txt" | head -1; echo "recheck exit ${PIPESTATUS[0]}"
scripts/vm.sh stop "$vm" >/dev/null 2>&1
[[ $drift_rc -eq 3 ]]
