#!/usr/bin/env bash
# Creates the drill cluster. Runs against the account of the CURRENT login
# session; there are no credentials in this repository.
#   scripts/apply.sh            # preflight, plan, show it, stop
#   scripts/apply.sh --yes      # preflight, plan, apply, bootstrap Argo CD
#   scripts/apply.sh --dry-run  # print the steps only
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"
mode=${1:-plan}
TTL_HOURS=${TTL_HOURS:-4}

if [ "$mode" = "--dry-run" ]; then
  cat <<TXT
1. scripts/preflight.sh
2. write tofu/drill.auto.tfvars (operator_cidr=<your IP>/32, expires_at=now+${TTL_HOURS}h, bucket_suffix=<account id>)
3. tofu init; tofu plan -out drill.plan
4. (--yes) tofu apply drill.plan, then scripts/bootstrap.sh
TXT
  exit 0
fi

"$(dirname "$0")/preflight.sh"
acct=$(aws sts get-caller-identity --query Account --output text)
ip=$(curl -fsS https://checkip.amazonaws.com | tr -d '[:space:]')
expires=$(date -u -d "+${TTL_HOURS} hours" +%Y-%m-%dT%H:%M:%SZ)
cat >"$DRILL_ROOT/tofu/drill.auto.tfvars" <<TFV
operator_cidr = "${ip}/32"
expires_at    = "${expires}"
bucket_suffix = "${acct}"
ttl_hours     = ${TTL_HOURS}
TFV
ev "drill window: expires_at=$expires (ttl ${TTL_HOURS}h), operator_cidr=${ip}/32"

cd "$DRILL_ROOT/tofu"
tofu init -input=false >/dev/null
tofu plan -input=false -out=drill.plan | tee "$EVIDENCE_DIR/tofu-plan.txt" | tail -n 5
if [ "$mode" != "--yes" ]; then
  ev "plan only. Re-run with --yes to apply."
  exit 0
fi

T0=$(now_ms); ev "APPLY START epoch_ms=$T0"
tofu apply -input=false drill.plan
T1=$(now_ms); ev "APPLY DONE epoch_ms=$T1 duration_s=$(( (T1 - T0) / 1000 ))"
"$DRILL_ROOT/scripts/bootstrap.sh"
