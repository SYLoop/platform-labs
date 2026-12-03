#!/usr/bin/env bash
# Track 1 measured evidence on the local stack (shared services must be
# up). Writes docs/evidence/track1/*.txt plus the JSON/Markdown reports
# the jobs produce. Secrets are never printed (keys are read from the env
# file into variables and only sent as headers).
#
#   HOST_GATEWAY=1 scripts/evidence.sh
set -euo pipefail
cd "$(dirname "$0")/.."
E=docs/evidence/track1
mkdir -p "$E" && chmod a+rwx "$E"  # jobs run as uid 10001
L=scripts/local.sh
ENV_FILE=${ENV_FILE:-$HOME/.config/platform-labs/applied-ml-platform.env}
ts() { date -u +%Y-%m-%dT%H:%M:%SZ; }
timed() { local s; s=$(date +%s.%N); "$@"; echo "[elapsed $(echo "$(date +%s.%N) - $s" | bc) s]"; }

{ echo "# $(ts) stack up: bootstrap on shared services + MLflow"; timed $L up; } 2>&1 | tee "$E/01-stack-up.txt"
{ echo "# $(ts) ingest (UCI download, sha256 pin, shared MinIO)"; timed $L run python -m mlplatform.data ingest
  echo "# second run is idempotent"; timed $L run python -m mlplatform.data ingest
  echo "# slices"; $L run python -m mlplatform.data summary; } 2>&1 | grep -v 'WARNING\|warn(' | tee "$E/02-ingest.txt"
{ echo "# $(ts) initial training (baseline + XGBoost, register champion)"; timed $L run python -m mlplatform.train initial; } \
  2>&1 | grep -v 'WARNING\|warn(' | tee "$E/03-initial-training.txt"
{ echo "# $(ts) prediction API"; timed $L api; } 2>&1 | tee "$E/04-api-up.txt"
for i in 1 2 3 4 5; do
  { echo "# $(ts) scheduled retraining run $i"; timed $L run python -m mlplatform.retrain; } 2>&1 | grep -v 'WARNING\|warn(' \
    | tee -a "$E/05-retraining-runs.txt"
done
{ echo "# $(ts) registry + retraining history from the MLflow server"; $L run python -m mlplatform.inspect_registry; } \
  2>&1 | grep -v 'WARNING\|warn(' | tee "$E/06-registry.txt"

# shellcheck disable=SC1090
API_KEYS=$(grep '^API_KEYS=' "$ENV_FILE" | cut -d= -f2-)
key() { echo "$API_KEYS" | tr ',' '\n' | sed -n "s/^$1://p"; }
API=${API_URL:-http://172.17.0.1:8090}
REC='{"age":41,"job":"technician","marital":"married","education":"university.degree","default":"no","housing":"yes","loan":"no","contact":"cellular","month":"oct","day_of_week":"thu","campaign":1,"pdays":6,"previous":1,"poutcome":"success","emp.var.rate":-3.4,"cons.price.idx":92.431,"cons.conf.idx":-26.9,"euribor3m":0.754,"nr.employed":5017.5}'
REC2='{"age":35,"job":"blue-collar","marital":"married","education":"basic.9y","default":"unknown","housing":"no","loan":"no","contact":"telephone","month":"may","day_of_week":"mon","campaign":3,"pdays":999,"previous":0,"poutcome":"nonexistent","emp.var.rate":1.1,"cons.price.idx":93.994,"cons.conf.idx":-36.4,"euribor3m":4.857,"nr.employed":5191}'
{
  echo "# $(ts) API checks against $API"
  sleep 16  # > MODEL_REFRESH_S: the API re-resolves the champion alias
  echo "## GET /health"; curl -s "$API/health"; echo
  echo "## GET /v1/model (viewer)"; curl -s -H "X-API-Key: $(key viewer)" "$API/v1/model"; echo
  echo "## POST /v1/predict (scorer), 2 records"
  curl -s -w '\n[http %{http_code}, %{time_total} s]\n' -H "X-API-Key: $(key scorer)" -H 'content-type: application/json' \
    -d "{\"records\":[$REC,$REC2]}" "$API/v1/predict"
  echo "## RBAC: no key / viewer predicting / scorer reloading / admin reloading"
  curl -s -o /dev/null -w 'no key -> %{http_code}\n' "$API/v1/model"
  curl -s -o /dev/null -w 'viewer predict -> %{http_code}\n' -H "X-API-Key: $(key viewer)" -H 'content-type: application/json' -d "{\"records\":[$REC]}" "$API/v1/predict"
  curl -s -o /dev/null -w 'scorer reload -> %{http_code}\n' -X POST -H "X-API-Key: $(key scorer)" "$API/v1/admin/reload"
  curl -s -w '  admin reload -> %{http_code}\n' -X POST -H "X-API-Key: $(key admin)" "$API/v1/admin/reload"
  echo "## input validation (expect 422 each)"
  for bad in '"job":"astronaut"' '"age":5' '"duration":120' '"euribor3m":"high"'; do
    body=$(echo "$REC" | sed "s/}\$/,$bad}/")  # duplicate key: JSON last value wins
    curl -s -o /dev/null -w "$bad -> %{http_code}\n" -H "X-API-Key: $(key scorer)" -H 'content-type: application/json' -d "{\"records\":[$body]}" "$API/v1/predict"
  done
  echo "## latency: 200 sequential single-record predictions"
  python3 - "$API" "$(key scorer)" "$REC" <<'PY'
import json, statistics, sys, time, urllib.request
api, k, rec = sys.argv[1], sys.argv[2], json.loads(sys.argv[3])
body = json.dumps({"records": [rec]}).encode()
lat = []
for _ in range(200):
    req = urllib.request.Request(api + "/v1/predict", body, {"X-API-Key": k, "content-type": "application/json"})
    t = time.perf_counter(); urllib.request.urlopen(req).read(); lat.append((time.perf_counter() - t) * 1000)
lat.sort()
print(f"n=200 p50={statistics.median(lat):.1f} ms p95={lat[189]:.1f} ms max={lat[-1]:.1f} ms")
PY
} 2>&1 | tee "$E/07-api.txt"
