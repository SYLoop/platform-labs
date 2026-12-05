#!/usr/bin/env bash
# Last provisioner of ubuntu-base: generalize the image so each VM made from
# it gets its own identity. Runs as root via sudo.
set -euo pipefail
export DEBIAN_FRONTEND=noninteractive
apt-get -y -qq autoremove --purge >/dev/null
apt-get -y -qq clean
rm -rf /var/lib/apt/lists/* /tmp/* /var/tmp/*
# New SSH host keys and machine-id per instance.
rm -f /etc/ssh/ssh_host_*
cat > /etc/systemd/system/regen-ssh-host-keys.service <<'UNIT'
[Unit]
Description=Regenerate SSH host keys on first boot
Before=ssh.service
ConditionPathExistsGlob=!/etc/ssh/ssh_host_*_key
[Service]
Type=oneshot
ExecStart=/usr/bin/ssh-keygen -A
[Install]
WantedBy=multi-user.target
UNIT
systemctl enable regen-ssh-host-keys.service >/dev/null
truncate -s 0 /etc/machine-id
rm -f /var/lib/dbus/machine-id
cloud-init clean --logs >/dev/null 2>&1 || true
journalctl --rotate >/dev/null 2>&1 || true
journalctl --vacuum-time=1s >/dev/null 2>&1 || true
# Zero free space so qcow2 compression can drop it.
dd if=/dev/zero of=/zero.fill bs=1M status=none 2>/dev/null || true
rm -f /zero.fill
sync
echo "cleanup: done"
