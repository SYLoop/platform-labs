#!/usr/bin/env bash
# Full evidence run from a FRESH seed, recorded into docs/evidence/.
# Requires shared-services running (infra/local/shared-services.sh up).
# DESTRUCTIVE for this project's own state only: drops its databases,
# replication slot, buckets' objects and volumes, then rebuilds everything.
set -euo pipefail
cd "$(dirname "$0")/.."
OUT=docs/evidence
L=scripts/local.sh
mkdir -p "$OUT" && chmod 777 "$OUT"
rm -f "$OUT"/*.txt "$OUT"/*.json "$OUT"/*.md
stamp() { date '+%Y-%m-%d %H:%M:%S %Z'; }
rec() { local f="$OUT/$1"; shift; { echo "# $(stamp)"; echo "\$ $*"; "$@"; } 2>&1 | tee "$f"; }
SHARED_PG=shared-services-postgres-1
psql_admin() { docker exec "$SHARED_PG" psql -U platform -d agentic_retrieval -v ON_ERROR_STOP=1 -tAc "$1"; }

echo "== reset project state"
$L down >/dev/null 2>&1 || true
psql_admin "SELECT pg_drop_replication_slot(slot_name) FROM pg_replication_slots WHERE slot_name = 'rtdp_commerce'" || true
for db in commerce marquez schema_registry; do
  psql_admin "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '$db'" >/dev/null || true
  psql_admin "DROP DATABASE IF EXISTS $db"
done
$L compose build -q
$L compose run --rm -T bootstrap python - <<'PY'
import os
from minio import Minio
c = Minio("minio:9000", access_key=os.environ["MINIO_ROOT_USER"], secret_key=os.environ["MINIO_ROOT_PASSWORD"], secure=False)
for b in ("rtdp-lake", "rtdp-warehouse", "rtdp-evidence"):
    if c.bucket_exists(b):
        for o in c.list_objects(b, recursive=True):
            c.remove_object(b, o.object_name)
print("buckets emptied")
PY

echo "== 01 stack up + fresh seed"
rec 01-stack-up.txt $L compose up -d --wait kafka apicurio connect marquez marquez-web
rec 02-seed.txt $L run python -m dataplatform.source.generator seed --seed 42 --customers 2000 --orders 20000
rec 03-connector.txt $L compose up -d sink
sleep 10
rec 03b-cdc-topics.txt sh -c "curl -s localhost:18083/connectors/commerce-postgres/status; echo; docker exec real-time-data-platform-kafka-1 /opt/kafka/bin/kafka-get-offsets.sh --bootstrap-server localhost:9092 --topic-partitions commerce.shop.customers:0,commerce.shop.orders:0,commerce.shop.payments:0; curl -s localhost:18080/apis/registry/v3/search/artifacts?limit=50 | python3 -c 'import sys,json; d=json.load(sys.stdin); print(d[\"count\"], \"schema artifacts in Apicurio\")'"
echo "== wait for snapshot in the lake"
for i in $(seq 1 60); do
  n=$($L run python -c "from dataplatform.warehouse.duck import connect, init_raw; c=connect(':memory:'); init_raw(c); print(sum(c.execute(f'select count(*) from raw.{t}').fetchone()[0] for t in ('customers','orders','payments')))" 2>/dev/null | tail -1 || echo 0)
  [ "$n" = 42000 ] && break; sleep 3
done
rec 04-dbt-fresh-seed.txt $L run sh -c "python -m dataplatform.warehouse.duck init && cd /app/dbt && dbt source freshness && dbt-ol build && cd /app && python -m dataplatform.governance.enforce check && python -m dataplatform.governance.enforce publish"
rec 05-cdc-lag.txt $L run python -m dataplatform.bench.cdc_lag --probes 300 --load-rate 50 --out /evidence/05-cdc-lag
rec 06-dbt-after-load.txt $L run sh -c "cd /app/dbt && dbt-ol build | tail -4 && cd /app && python -m dataplatform.governance.enforce publish"
rec 07-lineage.txt $L run python -m dataplatform.lineage_export --dataset warehouse.marts.mart_daily_revenue --field currency --out /evidence/07-lineage-mart_daily_revenue.currency
rec 08-masking-proof.txt $L run python -m dataplatform.governance.masking_proof --limit 3
rec 09-age-dataset.txt $L run python -m dataplatform.source.generator age --share 0.08 --days 900
rec 10-retention.txt $L run python -m dataplatform.governance.retention
SUBJECT=${SUBJECT:-1234}
rec 11-erasure.txt $L run python -m dataplatform.governance.erasure --subject "$SUBJECT" --request-id REQ-EVIDENCE-001
$L api >/dev/null
sleep 3
set -a; . "${ENV_FILE:-$HOME/.config/platform-labs/real-time-data-platform.env}"; set +a
key() { echo "$API_KEYS" | tr , '\n' | grep "^$1:" | cut -d: -f2; }
rec 12-api.txt sh -c "
echo '--- reader /v1/customers/1'; curl -s -H 'X-API-Key: $(key reader)' localhost:18010/v1/customers/1; echo
echo '--- analyst /v1/customers/1'; curl -s -H 'X-API-Key: $(key analyst)' localhost:18010/v1/customers/1; echo
echo '--- admin /v1/customers/1'; curl -s -H 'X-API-Key: $(key admin)' localhost:18010/v1/customers/1; echo
echo '--- reader /v1/customers/$SUBJECT (erased subject)'; curl -s -w ' HTTP %{http_code}' -H 'X-API-Key: $(key reader)' localhost:18010/v1/customers/$SUBJECT; echo
echo '--- reader /v1/daily-revenue?days=1'; curl -s -H 'X-API-Key: $(key reader)' 'localhost:18010/v1/daily-revenue?days=1'; echo
echo '--- reader /v1/customers/risk?flag=high&limit=2'; curl -s -H 'X-API-Key: $(key reader)' 'localhost:18010/v1/customers/risk?flag=high&limit=2'; echo
echo '--- no key'; curl -s -w ' HTTP %{http_code}' localhost:18010/v1/daily-revenue; echo
echo '--- latency: 200 x GET /v1/daily-revenue (reader)'
python3 - <<'PY'
import time, urllib.request, statistics
req = urllib.request.Request('http://localhost:18010/v1/daily-revenue?days=30', headers={'X-API-Key': '$(key reader)'})
xs = []
for _ in range(200):
    t = time.perf_counter(); urllib.request.urlopen(req).read(); xs.append((time.perf_counter() - t) * 1000)
xs.sort(); print(f'n=200 p50={xs[99]:.1f}ms p95={xs[189]:.1f}ms p99={xs[197]:.1f}ms max={xs[-1]:.1f}ms')
PY
"
rec 13-unit-tests.txt sh -c ".venv/bin/python -m pytest -q tests"
rec 14-resources.txt docker stats --no-stream --format 'table {{.Name}}\t{{.CPUPerc}}\t{{.MemUsage}}'
echo "== done: $(stamp)"
