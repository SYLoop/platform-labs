#!/usr/bin/env python3
"""images/manifest.json: one versioned entry per built image.

add   append the newest build from a Packer manifest (checksum computed here)
show  print the latest entry per image
"""
import argparse, datetime, hashlib, json, os, pathlib, re, subprocess, sys

ROOT = pathlib.Path(__file__).resolve().parent.parent
MANIFEST = ROOT / "images" / "manifest.json"


def sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def tool_version(cmd, pattern):
    try:
        out = subprocess.run(cmd, capture_output=True, text=True, timeout=60).stdout
    except (OSError, subprocess.TimeoutExpired):
        return None
    m = re.search(pattern, out)
    return m.group(1) if m else None


def provisioner_versions():
    return {
        "packer": tool_version(["packer", "version"], r"Packer v(\S+)"),
        "ansible-core": tool_version(["ansible", "--version"], r"ansible \[core ([^\]]+)\]"),
        "qemu": tool_version(["qemu-system-x86_64", "--version"], r"version (\S+)"),
        "packer-plugins": dict(re.findall(r"github\.com/hashicorp/(\w+)/packer-plugin-\w+?_v([\d.]+)_",
                                          subprocess.run(["packer", "plugins", "installed"],
                                                         capture_output=True, text=True).stdout)),
    }


def load():
    return json.loads(MANIFEST.read_text()) if MANIFEST.exists() else {"schema": 1, "images": []}


def cmd_add(a):
    pm = json.loads(pathlib.Path(a.packer_manifest).read_text())
    build = pm["builds"][-1]
    disk = next(f["name"] for f in build["files"] if f["name"].endswith(".qcow2") or "." not in os.path.basename(f["name"]))
    disk_path = pathlib.Path(disk)
    if not disk_path.is_absolute():
        disk_path = ROOT / disk_path
    info = json.loads(subprocess.run(["qemu-img", "info", "--output=json", str(disk_path)],
                                     capture_output=True, text=True, check=True).stdout)
    entry = {
        "name": a.image,
        "version": a.version,
        "built_at": datetime.datetime.fromtimestamp(build["build_time"], datetime.timezone.utc).isoformat(),
        "builder": build["builder_type"],
        "artifact": disk_path.name,
        "format": info["format"],
        "size_bytes": disk_path.stat().st_size,
        "virtual_size_bytes": info["virtual-size"],
        "sha256": sha256(disk_path),
        "build_seconds": a.build_seconds,
        "build_log": os.path.relpath(a.log, ROOT),
        "pipeline_build": os.environ.get("BUILD_BUILDID", "local"),
        "custom_data": build.get("custom_data", {}),
        "provisioners": provisioner_versions(),
    }
    m = load()
    m["images"].append(entry)
    MANIFEST.parent.mkdir(parents=True, exist_ok=True)
    MANIFEST.write_text(json.dumps(m, indent=2) + "\n")
    json.dump(entry, sys.stdout, indent=2)
    print()


def cmd_show(_):
    latest = {}
    for e in load()["images"]:
        latest[e["name"]] = e
    json.dump(latest, sys.stdout, indent=2)
    print()


p = argparse.ArgumentParser(description=__doc__)
sub = p.add_subparsers(dest="cmd", required=True)
s = sub.add_parser("add")
s.add_argument("--image", required=True)
s.add_argument("--version", required=True)
s.add_argument("--packer-manifest", required=True)
s.add_argument("--build-seconds", type=int, required=True)
s.add_argument("--log", required=True)
s.set_defaults(fn=cmd_add)
s = sub.add_parser("show")
s.set_defaults(fn=cmd_show)
a = p.parse_args()
a.fn(a)
