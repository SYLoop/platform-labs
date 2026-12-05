#!/usr/bin/env bash
# Cross-check: run the platform's dbt project (unchanged models) over the Spark scale
# dataset in a separate DuckDB warehouse, then compare mart_daily_revenue row by row with
# the Spark output. Runs in the RTDP app image; S3 credentials come from the local env file.
set -euo pipefail
HERE="$(cd "$(dirname "$0")" && pwd)"
RTDP="$(cd "$HERE/../.." && pwd)"
OUT="$RTDP/docs/evidence/batch-processing"
set -a; . ~/.config/platform-labs/real-time-data-platform.env; set +a
IMAGE="${RTDP_APP_IMAGE:-ghcr.io/yansigit/real-time-data-platform:dev}"
WORK=/tmp/rtdp-scale-dbt; mkdir -p "$WORK"; chmod 777 "$WORK"
sg docker -c "docker run --rm --network host --add-host minio:172.17.0.1 -e TZ=UTC \
  -e S3_ENDPOINT=http://172.17.0.1:9000 -e S3_ACCESS_KEY=rtdp-pipeline -e S3_SECRET_KEY='$PIPELINE_S3_SECRET' \
  -e LAKE_RAW_PREFIX=scale/raw -e WAREHOUSE_PATH=/work/scale.duckdb -e DBT_TARGET=duckdb \
  -e OPENLINEAGE_DISABLED=true -e PYTHONPATH=/app -e GOVERNANCE_HASH_SALT=crosscheck \
  -v $RTDP/dataplatform:/app/dataplatform:ro -v $HERE:/st:ro -v $WORK:/work \
  --entrypoint bash $IMAGE -c '
    set -e; cd /app
    python -m dataplatform.warehouse.duck init
    cd dbt && t0=\$(date +%s.%N) && dbt run --select +mart_daily_revenue --target-path /tmp/t --log-path /tmp/l | tee /work/dbt-run.txt && echo dbt_wall_seconds=\$(echo \$(date +%s.%N) - \$t0 | bc 2>/dev/null || python -c \"import time;print(time.time()-\$t0)\") > /work/dbt-time.txt
    python /st/compare.py /work/scale.duckdb > /work/compare.json'"
cp "$WORK/dbt-run.txt" "$OUT/dbt-crosscheck-run.txt"
cp "$WORK/dbt-time.txt" "$OUT/dbt-crosscheck-time.txt" || true
cp "$WORK/compare.json" "$OUT/crosscheck-spark-vs-dbt.json"
cat "$OUT/crosscheck-spark-vs-dbt.json"
