#!/usr/bin/env bash
# Write .secrets/windows-ansible.yml (gitignored) with the build password, so
# the password reaches Ansible as an extra-vars file instead of a command line.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
python3 -c 'import json,sys;print("ansible_password: "+json.dumps(open(".secrets/windows-admin-password").read()))' > .secrets/windows-ansible.yml
