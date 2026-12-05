#!/usr/bin/env bash
# Boot a built image on a throwaway copy-on-write overlay (the image itself is
# never modified) and stop it again.
#   scripts/vm.sh start <name> <image.qcow2> [ssh|winrm]   -> prints the forwarded host port
#   scripts/vm.sh stop  <name>
#   scripts/vm.sh port  <name>
# State lives in $GIF_OUTPUT_ROOT/vms/<name>/ (outside the project tree).
set -euo pipefail
cd "$(dirname "$0")/.."
. scripts/env.sh
cmd="${1:?start|stop|port}"; name="${2:?vm name}"
dir="${GIF_OUTPUT_ROOT}/vms/${name}"
kvm_group="$(stat -c %G /dev/kvm 2>/dev/null || echo kvm)"
run() { if [[ -w /dev/kvm ]]; then "$@"; else sg "$kvm_group" -c "$(printf '%q ' "$@")"; fi; }
free_port() { python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])'; }
case "$cmd" in
  start)
    image="$(realpath "${3:?image}")"; kind="${4:-ssh}"
    mkdir -p "$dir"
    [[ -f "$dir/pid" ]] && kill -0 "$(cat "$dir/pid")" 2>/dev/null && { echo "vm $name already running" >&2; exit 1; }
    rm -f "$dir/overlay.qcow2"
    qemu-img create -q -f qcow2 -F qcow2 -b "$image" "$dir/overlay.qcow2"
    port="$(free_port)"; echo "$port" > "$dir/port"
    # Second forward to guest tcp/8080: an inbound probe that must be dropped
    # by the host firewall (default-deny) while the management port answers.
    probe="$(free_port)"; echo "$probe" > "$dir/probe-port"
    if [[ "$kind" == winrm ]]; then
      fwd="hostfwd=tcp:127.0.0.1:${port}-:5986,hostfwd=tcp:127.0.0.1:${probe}-:8080"; dev="e1000"; disk="if=ide"; mem=4096
    else
      fwd="hostfwd=tcp:127.0.0.1:${port}-:22,hostfwd=tcp:127.0.0.1:${probe}-:8080"; dev="virtio-net"; disk="if=virtio"; mem=2048
    fi
    run qemu-system-x86_64 -name "$name" -machine type=pc,accel=kvm -cpu host -smp 2 -m "$mem" -rtc base=utc \
      -drive "file=$dir/overlay.qcow2,format=qcow2,$disk" \
      -netdev "user,id=n0,$fwd" -device "$dev,netdev=n0" \
      -display none -serial "file:$dir/serial.log" -daemonize -pidfile "$dir/pid"
    echo "$port"
    ;;
  port) cat "$dir/port" ;;
  probe-port) cat "$dir/probe-port" ;;
  stop)
    if [[ -f "$dir/pid" ]]; then kill "$(cat "$dir/pid")" 2>/dev/null || true; sleep 2; rm -f "$dir/pid"; fi
    rm -f "$dir/overlay.qcow2"
    ;;
  *) echo "unknown command $cmd" >&2; exit 2 ;;
esac
