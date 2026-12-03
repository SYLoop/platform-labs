#!/usr/bin/env bash
# Surface 4: AWS Load Balancer Controller. One ALB (ingress group) fronts
# tenant-web (/) and the ledger (/ledger.txt), targets are pod IPs.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"
need kubectl aws curl jq
ev "== surface 4: AWS Load Balancer Controller =="
check "controller Available" '^True$' \
  "$(kubectl -n kube-system get deploy aws-load-balancer-controller -o jsonpath='{.status.conditions[?(@.type=="Available")].status}')"
T0=$(now_ms)
host=""
for _ in $(seq 1 60); do host=$(alb_host || true); [ -n "$host" ] && break; sleep 5; done
check "Ingress has an ALB hostname" '\.elb\.amazonaws\.com$' "$host"
ev "ALB hostname assigned after $(( ($(now_ms) - T0) / 1000 ))s of waiting"
arn=$(aws elbv2 describe-load-balancers --query "LoadBalancers[?DNSName=='$host'].LoadBalancerArn" --output text)
for _ in $(seq 1 60); do
  st=$(aws elbv2 describe-load-balancers --load-balancer-arns "$arn" --query 'LoadBalancers[0].State.Code' --output text)
  [ "$st" = active ] && break; sleep 5
done
check "ALB state" '^active$' "$st"
check "ALB scheme/type" '^internet-facing application$' \
  "$(aws elbv2 describe-load-balancers --load-balancer-arns "$arn" --query 'LoadBalancers[0].[Scheme,Type]' --output text | awk '{print $1" "$2}')"
check "ALB carries the drill tag" 'eks-operations-drill' \
  "$(aws elbv2 describe-tags --resource-arns "$arn" --query "TagDescriptions[0].Tags[?Key=='drill'].Value" --output text)"
# targets healthy: ip targets, 2 web + 1 ledger
for _ in $(seq 1 60); do
  states=$(for tg in $(aws elbv2 describe-target-groups --load-balancer-arn "$arn" --query 'TargetGroups[].TargetGroupArn' --output text); do
    aws elbv2 describe-target-health --target-group-arn "$tg" --query 'TargetHealthDescriptions[].TargetHealth.State' --output text
  done | tr '\t' '\n' | sort | uniq -c | tr -s ' ' | tr '\n' ';')
  case "$states" in *unhealthy*|*initial*|*draining*) sleep 5;; *) break;; esac
done
check "all targets healthy (3 = 2 web + 1 ledger)" '3 healthy' "$states"
check "target type is ip" '^ip$' "$(aws elbv2 describe-target-groups --load-balancer-arn "$arn" --query 'TargetGroups[0].TargetType' --output text)"
code=$(curl -s -o /tmp/alb-body -m 10 -w '%{http_code}' "http://$host/health" || true)
check "GET / path through the ALB" '^200$' "$code"
check "web answers as the tenant on this cluster" 'tenant-alpha@eks-drill' "$(curl -s -m 10 "http://$host/" || true)"
check "ledger is served through the same ALB" '^[0-9]+ [0-9]+ [0-9TZ:-]+ eks-drill$' "$(curl -s -m 10 "http://$host/ledger.txt" | tail -n1 || true)"
finish alb
