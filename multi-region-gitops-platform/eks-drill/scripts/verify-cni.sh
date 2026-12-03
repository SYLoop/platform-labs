#!/usr/bin/env bash
# Surface 2: VPC CNI. Default networking, then NetworkPolicy enforcement
# (enableNetworkPolicy=true, the eBPF agent in the aws-node DaemonSet).
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"
need kubectl jq
ev "== surface 2: VPC CNI =="
VPC_CIDR=$(tofu_out vpc_id >/dev/null 2>&1 && aws ec2 describe-vpcs --vpc-ids "$(tofu_out vpc_id)" --query 'Vpcs[0].CidrBlock' --output text || echo 10.20.0.0/16)
P=${VPC_CIDR%.*.*}

check "aws-node DaemonSet ready on both nodes" '^2 2$' \
  "$(kubectl -n kube-system get ds aws-node -o jsonpath='{.status.desiredNumberScheduled} {.status.numberReady}')"
check "network policy agent enabled" 'enable-network-policy=true' \
  "$(kubectl -n kube-system get ds aws-node -o json | jq -r '[.spec.template.spec.containers[].args // [] | .[]] | join(" ")')"
check "pods have VPC addresses (no overlay)" "^${P//./\\.}\\." \
  "$(kubectl -n "$NS" get pod -l app.kubernetes.io/name=web -o jsonpath='{.items[0].status.podIP}')"

web_ip=$(kubectl -n "$NS" get pod -l app.kubernetes.io/name=web -o jsonpath='{.items[0].status.podIP}')
other=drill-netpol-probe
kubectl create namespace "$other" --dry-run=client -o yaml | kubectl apply -f - >/dev/null
# A one-shot curl pod that satisfies Pod Security "restricted"; prints the
# HTTP status (000 when the connection is dropped).
probe() { # probe <namespace> -> http code
  local ns=$1 name="probe-$RANDOM"
  kubectl -n "$ns" apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Pod
metadata: {name: $name}
spec:
  restartPolicy: Never
  automountServiceAccountToken: false
  securityContext: {runAsNonRoot: true, runAsUser: 65534, seccompProfile: {type: RuntimeDefault}}
  containers:
    - name: curl
      image: curlimages/curl:8.11.1
      command: ["curl", "-s", "-o", "/dev/null", "-m", "5", "-w", "%{http_code}", "http://${web_ip}:8080/health"]
      securityContext: {allowPrivilegeEscalation: false, capabilities: {drop: ["ALL"]}}
YAML
  for _ in $(seq 1 60); do
    ph=$(kubectl -n "$ns" get pod "$name" -o jsonpath='{.status.phase}' 2>/dev/null)
    case "$ph" in Succeeded|Failed) break;; esac; sleep 1
  done
  kubectl -n "$ns" logs "$name" 2>/dev/null || true
  kubectl -n "$ns" delete pod "$name" --wait=false >/dev/null 2>&1 || true
}
same=$(probe "$NS")
check "same-namespace client reaches web (allowed)" '^200$' "$same"
cross=$(probe "$other")
check "other-namespace client is BLOCKED (default-deny enforced)" '^000$' "$cross"
kubectl delete namespace "$other" --wait=false >/dev/null
ev "NOTE delta vs AKS/Cilium: VPC CNI enforces standard Kubernetes NetworkPolicy only. No FQDN/L7 rules, no cluster-wide policy, no Hubble flow visibility, no Cilium identity-based policy; enforcement is eBPF at pod veth (needs Linux >= 5.10 nodes: AL2023 OK)."
finish cni
