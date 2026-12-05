#!/usr/bin/env bash
# Show the linux-baseline settings in effect on a booted VM:
#   scripts/linux-verify.sh <vm name>  > report.txt
set -uo pipefail
cd "$(dirname "$0")/.."
port="$(scripts/vm.sh port "$1")"; probe="$(scripts/vm.sh probe-port "$1")"
S="ssh -q -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -i .secrets/build_ed25519 -p $port packer@127.0.0.1"
echo "# linux-baseline in effect on VM $1 ($(date -u +%FT%TZ))"
echo; echo '$ sshd -T (effective settings)'
$S 'sudo sshd -T | grep -E "^(passwordauthentication|permitrootlogin|kbdinteractiveauthentication|authenticationmethods|allowgroups|maxauthtries|x11forwarding) "'
echo; echo '$ password-only login attempt from outside the VM'
ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o PreferredAuthentications=password -o PubkeyAuthentication=no -o BatchMode=yes -p "$port" packer@127.0.0.1 true 2>&1 | tail -1
echo; echo '$ nft list ruleset'
$S 'sudo nft list ruleset'
echo; echo '$ inbound probe: a listener on guest tcp/8080, reached from outside the VM'
$S 'nohup python3 -m http.server 8080 >/dev/null 2>&1 & sleep 1; echo "guest loopback: $(curl -s -o /dev/null -w "%{http_code}" http://127.0.0.1:8080/)"'
code="$(curl -s -m 5 -o /dev/null -w '%{http_code}' "http://127.0.0.1:${probe}/")"
echo "from outside (host -> guest:8080): ${code:-000} (000 = no answer: dropped by the default-deny input policy)"
$S 'pkill -f "http.server 8080"; sudo journalctl -k --since "-1min" --no-pager | grep -m2 nft-input-drop'
echo; echo '$ auditctl -l'
$S 'sudo auditctl -l'
echo; echo '$ time / locale / services'
$S 'timedatectl show -p Timezone; cat /etc/default/locale; systemctl is-active nftables auditd chrony ssh | paste -sd" "; dpkg -l ufw telnet 2>/dev/null | grep -c "^ii" | sed "s/^/ufw+telnet installed: /"'
