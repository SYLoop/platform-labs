#!/usr/bin/env python3
"""Every rendered tenant foundation must carry the full isolation set:
default-deny NetworkPolicy (ingress+egress), ResourceQuota, LimitRange,
tenant-admin Role/RoleBinding, and a restricted-PSS Namespace."""
import glob, sys, yaml

failed = False
for path in sorted(glob.glob(sys.argv[1] + "/tenant-*-foundation-*.yaml")):
    docs = [d for d in yaml.safe_load_all(open(path)) if d]
    kinds = {(d["kind"], d["metadata"]["name"]) for d in docs}
    need = {("ResourceQuota", "tenant-quota"), ("LimitRange", "tenant-limits"),
            ("NetworkPolicy", "default-deny-all"), ("Role", "tenant-admin"),
            ("RoleBinding", "tenant-admin")}
    missing = need - kinds
    deny = [d for d in docs if d["kind"] == "NetworkPolicy" and d["metadata"]["name"] == "default-deny-all"]
    if deny and (deny[0]["spec"].get("podSelector") != {} or sorted(deny[0]["spec"]["policyTypes"]) != ["Egress", "Ingress"]):
        missing.add(("NetworkPolicy", "default-deny-all must select all pods, Ingress+Egress"))
    ns = [d for d in docs if d["kind"] == "Namespace"]
    if not ns or ns[0]["metadata"]["labels"].get("pod-security.kubernetes.io/enforce") != "restricted":
        missing.add(("Namespace", "pod-security restricted"))
    status = "ok" if not missing else "MISSING " + ", ".join(f"{k}/{n}" for k, n in sorted(missing))
    print(f"{path}: {status}")
    failed |= bool(missing)
sys.exit(1 if failed else 0)
