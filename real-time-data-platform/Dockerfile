# One image for every Real-Time Data Platform process: seeded generator,
# connector registration, Kafka -> parquet lake sink, dbt (+ OpenLineage),
# governance jobs and the read API. Non-root, no .pyc writes, DuckDB
# extensions baked in so pods run with a read-only root filesystem and
# no internet access at runtime.
FROM python:3.12-slim

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PIP_NO_CACHE_DIR=1 \
    PIP_DISABLE_PIP_VERSION_CHECK=1 \
    DEBIAN_FRONTEND=noninteractive \
    DUCKDB_EXTENSION_DIRECTORY=/opt/duckdb-extensions \
    DBT_PROFILES_DIR=/app/dbt \
    DBT_PROJECT_DIR=/app/dbt \
    DBT_TARGET_PATH=/tmp/dbt-target \
    DBT_LOG_PATH=/tmp/dbt-logs \
    DBT_SEND_ANONYMOUS_USAGE_STATS=false \
    CATALOG_PATH=/app/catalog/classification.yaml \
    CONNECTOR_DIR=/app/connectors

RUN apt-get update \
    && apt-get upgrade -y --no-install-recommends \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app
COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt

# Fetched over HTTPS and installed from the file (plain-HTTP extension
# downloads are refused by some egress proxies).
RUN python - <<'PY'
import duckdb, gzip, os, urllib.request
d = os.environ["DUCKDB_EXTENSION_DIRECTORY"]
v = duckdb.__version__
url = f"https://extensions.duckdb.org/v{v}/linux_amd64/httpfs.duckdb_extension.gz"
req = urllib.request.Request(url, headers={"User-Agent": "duckdb-image-build"})
raw = gzip.decompress(urllib.request.urlopen(req, timeout=120).read())
open("/tmp/httpfs.duckdb_extension", "wb").write(raw)
c = duckdb.connect(config={"extension_directory": d})
c.execute("INSTALL '/tmp/httpfs.duckdb_extension'")
c.execute("LOAD httpfs")
os.remove("/tmp/httpfs.duckdb_extension")
PY
RUN chmod -R a+rX /opt/duckdb-extensions

COPY dataplatform ./dataplatform
COPY dbt ./dbt
COPY catalog ./catalog
COPY connectors ./connectors

RUN groupadd --system --gid 10001 app \
    && useradd --system --uid 10001 --gid 10001 --home-dir /tmp --no-create-home app \
    && mkdir -p /data && chown 10001:10001 /data
USER 10001

EXPOSE 8000
CMD ["uvicorn", "dataplatform.api.main:app", "--host", "0.0.0.0", "--port", "8000"]
