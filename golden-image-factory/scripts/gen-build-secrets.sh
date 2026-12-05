#!/usr/bin/env bash
# Generate the per-build secrets into .secrets/ (gitignored):
#   build_ed25519(.pub)      SSH key Packer and the smoke tests use for ubuntu-base
#   windows-admin-password   Administrator / WinRM password for windows-base
# Existing files are kept so a rebuild and its smoke test use the same values;
# pass --rotate to replace them.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
mkdir -p .secrets
if [[ "${1:-}" == "--rotate" ]]; then rm -f .secrets/build_ed25519 .secrets/build_ed25519.pub .secrets/windows-admin-password; fi
[[ -f .secrets/build_ed25519 ]] || ssh-keygen -q -t ed25519 -N '' -C "golden-image-factory-build" -f .secrets/build_ed25519
if [[ ! -f .secrets/windows-admin-password ]]; then
  # 24 chars from 4 classes so it satisfies the Windows complexity policy.
  python3 - > .secrets/windows-admin-password <<'PY'
import secrets, string
classes = [string.ascii_uppercase, string.ascii_lowercase, string.digits, "!#%+-=_"]
pw = [secrets.choice(c) for c in classes] + [secrets.choice("".join(classes)) for _ in range(20)]
secrets.SystemRandom().shuffle(pw)
print("".join(pw), end="")
PY
fi
echo "build secrets ready in $(pwd)/.secrets (gitignored)"
