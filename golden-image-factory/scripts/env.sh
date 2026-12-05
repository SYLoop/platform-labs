# Sourced by the scripts. Build output (qcow2 images, Packer manifests, VM
# overlays) lives outside the project tree so scanners and git never walk
# multi-GB images. Override with GIF_OUTPUT_ROOT.
export GIF_OUTPUT_ROOT="${GIF_OUTPUT_ROOT:-$HOME/golden-image-output}"
mkdir -p "$GIF_OUTPUT_ROOT"
