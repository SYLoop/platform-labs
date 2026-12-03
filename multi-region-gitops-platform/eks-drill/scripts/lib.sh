#!/usr/bin/env bash
# Shared helpers for the drill scripts. Sourced, not executed.
# Every script appends timestamped lines to $EVIDENCE_DIR/run.log so the
# drill report is written from what actually happened.

DRILL_REGION=${DRILL_REGION:-us-west-2}
EXPECTED_ACCOUNT=${EXPECTED_ACCOUNT:-682420200839}
CLUSTER=${CLUSTER:-eks-drill}
# shellcheck disable=SC2034  # used by the sourcing scripts
DRILL_TAG_KEY=drill
# shellcheck disable=SC2034
DRILL_TAG_VALUE=eks-operations-drill
DRILL_ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)
EVIDENCE_DIR=${EVIDENCE_DIR:-$DRILL_ROOT/evidence}
NS=${TENANT_NAMESPACE:-tenant-alpha}
export AWS_PAGER="" AWS_DEFAULT_REGION=$DRILL_REGION AWS_REGION=$DRILL_REGION

now_ms() { python3 -c 'import time; print(int(time.time()*1000))'; }
stamp()  { date +"%Y-%m-%dT%H:%M:%S.%3N%z"; }

mkdir -p "$EVIDENCE_DIR"
ev() { printf '%s %s\n' "$(stamp)" "$*" | tee -a "$EVIDENCE_DIR/run.log" >&2; }
die() { ev "FATAL: $*"; exit 1; }

need() { for c in "$@"; do command -v "$c" >/dev/null 2>&1 || die "missing tool: $c"; done; }

# PASS/FAIL line with the command and the expected text, for the report.
FAILS=0
check() { # check <name> <expected-regex> <actual>
  if printf '%s' "$3" | grep -Eq "$2"; then
    ev "PASS $1 (expected /$2/)"
  else
    ev "FAIL $1 (expected /$2/, got: $(printf '%s' "$3" | head -c 300 | tr '\n' ' '))"
    FAILS=$((FAILS + 1))
  fi
}
finish() { if [ "$FAILS" -eq 0 ]; then ev "RESULT $1: PASS"; else ev "RESULT $1: FAIL ($FAILS check(s))"; exit 1; fi; }

tofu_out() { tofu -chdir="$DRILL_ROOT/tofu" output -raw "$1"; }

# The ALB host, once the Ingress has one.
alb_host() { kubectl -n "$NS" get ingress web -o jsonpath='{.status.loadBalancer.ingress[0].hostname}'; }
