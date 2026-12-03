# One image for every Applied ML Platform track-1 process: MLflow
# tracking/registry server, bootstrap, dataset ingest, training,
# scheduled retraining and the prediction API. Non-root, no .pyc writes,
# runs with a read-only root filesystem (writable /tmp only).
FROM python:3.12-slim

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PIP_NO_CACHE_DIR=1 \
    PIP_DISABLE_PIP_VERSION_CHECK=1 \
    MLFLOW_DISABLE_AGENT_HINT=1 \
    GIT_PYTHON_REFRESH=quiet \
    HOME=/tmp

RUN apt-get update \
    && apt-get upgrade -y --no-install-recommends \
    && apt-get install -y --no-install-recommends libgomp1 \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app
COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt

COPY mlplatform ./mlplatform

RUN groupadd --system --gid 10001 app \
    && useradd --system --uid 10001 --gid 10001 --home-dir /tmp --no-create-home app
USER 10001

EXPOSE 8000 5000
CMD ["uvicorn", "mlplatform.serving.main:app", "--host", "0.0.0.0", "--port", "8000"]
