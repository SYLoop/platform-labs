#!/usr/bin/env bash
# Local end-to-end bootstrap of Agentic Retrieval Platform, the same steps Ansible performs
# on a server (infra/ansible/tasks/sideprojects.yml), on deploy target
# k3s-in-docker:
#
#   1. the shared-services stack (once; reused if already running)
#   2. k3s + Argo CD + cluster registration (cluster.sh up)
#   3. the agentic-retrieval-platform-secrets Secret, built from the shared-services env
#      file — values never enter git and are never printed
#   4. the agentic-retrieval-platform-root app-of-apps
#      (cluster.sh apply agentic-retrieval-platform)
#
# Argo CD then creates the AppProject and ApplicationSet, which renders
# the `agentic-retrieval-platform` Application for this cluster's target; its seed Job (Sync hook, wave 0)
# seeds the corpus into the shared Postgres before the Deployment rolls.
#
#   ./agentic-retrieval-platform.sh up | down     (down removes the cluster; shared services
#                             stay up for other projects — stop them with
#                             ./shared-services.sh down)
set -euo pipefail

HERE=$(cd "$(dirname "$0")" && pwd)
export NAME=${NAME:-platform-labs-k3s}
export KUBECONFIG_OUT=${KUBECONFIG_OUT:-$HOME/.kube/platform-labs.yaml}
ENV_FILE=${ENV_FILE:-$HOME/.config/platform-labs/shared-services.env}

case "${1:-}" in
  up)
    "$HERE/shared-services.sh" up
    docker inspect "$NAME" >/dev/null 2>&1 || "$HERE/cluster.sh" up
    export KUBECONFIG=$KUBECONFIG_OUT
    kubectl create namespace agentic-retrieval-platform --dry-run=client -o yaml | kubectl apply -f -
    (
      # shellcheck disable=SC1090
      . "$ENV_FILE"
      # Values go through an fd (printf is a shell builtin), so they
      # never appear in a process argument list or in the output.
      kubectl -n agentic-retrieval-platform create secret generic agentic-retrieval-platform-secrets \
        --from-env-file=<(
          printf 'database-url=postgresql://%s:%s@postgres:5432/%s\n' \
            "$POSTGRES_USER" "$POSTGRES_PASSWORD" "$POSTGRES_DB"
          if [ -n "${OPENCODE_API_KEY:-}" ]; then
            printf 'opencode-api-key=%s\n' "$OPENCODE_API_KEY"
          fi
        ) --dry-run=client -o yaml | kubectl apply -f - >/dev/null
      echo "secret/agentic-retrieval-platform-secrets applied (values not shown)"
    )
    "$HERE/cluster.sh" apply agentic-retrieval-platform
    ;;
  down)
    "$HERE/cluster.sh" down
    ;;
  *)
    echo "usage: $0 up | down" >&2
    exit 2
    ;;
esac
