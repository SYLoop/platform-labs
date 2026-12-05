#!/usr/bin/env bash
# First provisioner of ubuntu-base: wait for cloud-init, record what the
# installer produced. Runs as root via sudo.
set -euo pipefail
cloud-init status --wait >/dev/null 2>&1 || true
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y -qq python3 python3-apt >/dev/null
echo "bootstrap: $(lsb_release -ds) kernel $(uname -r)"
