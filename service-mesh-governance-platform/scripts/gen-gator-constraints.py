#!/usr/bin/env python3
"""Regenerate policy-tests/constraints/ from deploy/gatekeeper/constraints/enforce.yaml.

gator evaluates objects without namespace metadata, so the generated copies
drop the namespaceSelector; everything else (kinds, parameters) is the
enforced constraint verbatim. CI regenerates and fails on any diff.
"""
import pathlib
import yaml

root = pathlib.Path(__file__).resolve().parent.parent
out = root / "policy-tests" / "constraints"
out.mkdir(parents=True, exist_ok=True)
for doc in yaml.safe_load_all((root / "deploy/gatekeeper/constraints/enforce.yaml").read_text()):
    if not doc:
        continue
    doc["spec"]["match"].pop("namespaceSelector", None)
    (out / f"{doc['metadata']['name']}.yaml").write_text(
        "# Generated from deploy/gatekeeper/constraints/enforce.yaml (namespaceSelector dropped for gator).\n"
        + yaml.safe_dump(doc, sort_keys=False))
