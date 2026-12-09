#!/usr/bin/env bash
# End-to-end run against the Argo CD deployment in the cluster (namespace
# device-registry), through port-forwards:
#   register -> cached read -> NATS event observed -> state change -> read returns the new state
# Also reports the cache hit ratio from /metrics. Needs kubectl (KUBECONFIG set), go, curl.
set -euo pipefail

NS=${NS:-device-registry}
FLEET=${FLEET:-sim-fleet}
DEV=${DEV:-e2e-$(date +%s | tail -c 7)}
ROOT=$(cd "$(dirname "$0")/.." && pwd)
WORK=$(mktemp -d)
trap 'kill $(jobs -p) 2>/dev/null || true; rm -rf "$WORK"' EXIT

API=http://127.0.0.1:18080
ADMIN=http://127.0.0.1:19090
key=$(kubectl -n "$NS" get secret device-registry-secrets -o jsonpath='{.data.api-keys}' | base64 -d \
  | tr ',' '\n' | sed -n "s/^$FLEET://p" | head -1)
[ -n "$key" ] || { echo "FAIL no API key for fleet $FLEET in secret device-registry-secrets"; exit 1; }

kubectl -n "$NS" port-forward svc/device-registry 18080:8080 >"$WORK/pf-api" 2>&1 &
kubectl -n "$NS" port-forward svc/device-registry-admin 19090:9090 >"$WORK/pf-admin" 2>&1 &
kubectl -n "$NS" port-forward svc/nats 14222:4222 >"$WORK/pf-nats" 2>&1 &
for _ in $(seq 1 30); do curl -sf "$API/healthz" >/dev/null && curl -sf "$ADMIN/metrics" >/dev/null && break; sleep 1; done

go -C "$ROOT" build -o "$WORK/natssub" ./tools/natssub
"$WORK/natssub" -url nats://127.0.0.1:14222 -subject "fleet.v1.$FLEET.$DEV.events" -n 2 >"$WORK/events.jsonl" 2>"$WORK/sub.err" &
SUB=$!
for _ in $(seq 1 30); do grep -q subscribed "$WORK/events.jsonl" 2>/dev/null && break; sleep 0.5; done
grep -q subscribed "$WORK/events.jsonl" || { echo "FAIL subscriber did not start"; cat "$WORK/sub.err"; exit 1; }

metric() { curl -sf "$ADMIN/metrics" | awk -v m="$1" '$1==m {print $2}'; }
hits=0 misses=0
status() { curl -s -o "$WORK/body" -w '%{http_code}' -H "X-API-Key: $key" -H 'Content-Type: application/json' "$@"; }
base="$API/v1/fleets/$FLEET/devices"

code=$(status -X POST -d "{\"id\":\"$DEV\",\"name\":\"e2e\",\"kind\":\"amr\"}" "$base")
[ "$code" = 201 ] || { echo "FAIL register: HTTP $code $(cat "$WORK/body")"; exit 1; }
echo "PASS register $DEV -> 201"

h0=$(metric device_registry_cache_hits_total)
code=$(status "$base/$DEV"); [ "$code" = 200 ] || { echo "FAIL first read: HTTP $code"; exit 1; }
code=$(status "$base/$DEV"); [ "$code" = 200 ] || { echo "FAIL cached read: HTTP $code"; exit 1; }
h1=$(metric device_registry_cache_hits_total)
[ "$(echo "${h1:-0} - ${h0:-0}" | bc)" = 1 ] || { echo "FAIL expected exactly one cache hit on the second read (hits $h0 -> $h1)"; exit 1; }
echo "PASS cached read: second GET served from Redis (cache hits $h0 -> $h1)"

code=$(status -X PUT -d '{"status":"active","battery":42,"position":{"x":1.5,"y":-2},"error":""}' "$base/$DEV/state")
[ "$code" = 200 ] || { echo "FAIL state update: HTTP $code $(cat "$WORK/body")"; exit 1; }
code=$(status "$base/$DEV")
grep -q '"battery":42' "$WORK/body" && grep -q '"x":1.5' "$WORK/body" \
  || { echo "FAIL read after state change returned stale state: $(cat "$WORK/body")"; exit 1; }
echo "PASS state change -> read returns battery 42 (cache invalidated on write)"

wait "$SUB" || { echo "FAIL NATS events not observed"; cat "$WORK/sub.err"; exit 1; }
grep -q '"event_type":"registered"' "$WORK/events.jsonl" && grep -q '"event_type":"state-changed"' "$WORK/events.jsonl" \
  || { echo "FAIL unexpected events:"; cat "$WORK/events.jsonl"; exit 1; }
echo "PASS NATS subscriber received registered and state-changed on fleet.v1.$FLEET.$DEV.events"

hits=$(metric device_registry_cache_hits_total); misses=$(metric device_registry_cache_misses_total)
echo "cache hits=${hits:-0} misses=${misses:-0} hit ratio=$(printf '%.3f' "$(echo "${hits:-0} / (${hits:-0} + ${misses:-0})" | bc -l)")"
echo "E2E OK device=$DEV"
