#!/usr/bin/env bash
# One command per image:  scripts/build-image.sh ubuntu|windows [extra packer args]
# Version = <UTC date>.<build number> (BUILD_BUILDID in Azure Pipelines,
# "local" otherwise). The full build log is kept under reports/builds/ and the
# result is appended to images/manifest.json.
set -euo pipefail
cd "$(dirname "$0")/.."
. scripts/env.sh
image="${1:?usage: build-image.sh ubuntu|windows [packer args]}"; shift || true
case "$image" in ubuntu|windows) ;; *) echo "unknown image $image" >&2; exit 2;; esac
scripts/gen-build-secrets.sh >/dev/null
version="$(date -u +%Y%m%d).${BUILD_BUILDID:-local$(date -u +%H%M)}"
mkdir -p reports/builds
log="reports/builds/${image}-base-${version}.log"
if [[ "$image" == windows ]]; then
  # Exported, never put on a command line (it would show in the process list).
  PKR_VAR_admin_password="$(cat .secrets/windows-admin-password)"; export PKR_VAR_admin_password
  scripts/windows-ansible-vars.sh
fi
# /dev/kvm is group-owned; run under that group when this shell lacks it.
kvm_group="$(stat -c %G /dev/kvm 2>/dev/null || echo kvm)"
run() { if [[ -w /dev/kvm ]]; then "$@"; else sg "$kvm_group" -c "$(printf '%q ' "$@")"; fi; }
packer init "packer/${image}" >/dev/null
start=$(date +%s)
set +e
run packer build -timestamp-ui -force -var "image_version=${version}" -var "output_root=${GIF_OUTPUT_ROOT}" "$@" "packer/${image}" 2>&1 \
  | sed -u 's/\x1b\[[0-9;]*m//g' | tee "$log"
rc=${PIPESTATUS[0]}
set -e
secs=$(( $(date +%s) - start ))
echo "build ${image}-base ${version}: exit ${rc} in ${secs}s" | tee -a "$log"
[[ $rc -eq 0 ]] || exit $rc
python3 scripts/manifest.py add --image "${image}-base" --version "$version" \
  --packer-manifest "${GIF_OUTPUT_ROOT}/packer-manifest-${image}.json" --build-seconds "$secs" --log "$log"
