#!/usr/bin/env bash
# Preflight: read-only. Confirms the right account, a live login session,
# budget headroom and that no earlier drill is still around.
#   scripts/preflight.sh
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"
need aws tofu kubectl helm jq curl python3

ev "preflight: caller identity"
ident=$(aws sts get-caller-identity --output json) || die "no AWS login session (run: aws login / aws sso login)"
acct=$(jq -r .Account <<<"$ident")
ev "account=$acct arn=$(jq -r .Arn <<<"$ident")"
[ "$acct" = "$EXPECTED_ACCOUNT" ] || die "account $acct is not the drill account $EXPECTED_ACCOUNT"

ev "preflight: budget (limit \$100/month)"
budgets=$(aws budgets describe-budgets --account-id "$acct" --output json 2>/dev/null || echo '{"Budgets":[]}')
if [ "$(jq '.Budgets|length' <<<"$budgets")" -eq 0 ]; then
  ev "WARN no AWS Budget found; check Billing > Cost Explorer by hand before continuing"
else
  jq -r '.Budgets[] | "budget \(.BudgetName): limit \(.BudgetLimit.Amount) \(.BudgetLimit.Unit), actual \(.CalculatedSpend.ActualSpend.Amount // "n/a"), forecast \(.CalculatedSpend.ForecastedSpend.Amount // "n/a")"' <<<"$budgets" | while read -r l; do ev "$l"; done
  # Refuse when month-to-date plus the drill estimate would exceed the limit.
  python3 - "$budgets" "${DRILL_ESTIMATE_USD:-6}" <<'PY' || die "budget headroom is below the drill estimate"
import json, sys
b = json.loads(sys.argv[1])["Budgets"]
est = float(sys.argv[2])
for x in b:
    lim = float(x["BudgetLimit"]["Amount"])
    act = float(x.get("CalculatedSpend", {}).get("ActualSpend", {}).get("Amount", 0))
    if act + est > lim:
        print(f"budget {x['BudgetName']}: {act}+{est} > {lim}", file=sys.stderr); sys.exit(1)
PY
fi

ev "preflight: no leftovers from an earlier drill"
if aws eks describe-cluster --name "$CLUSTER" >/dev/null 2>&1; then die "cluster $CLUSTER already exists; run scripts/teardown.sh first"; fi
left=$(aws resourcegroupstaggingapi get-resources --tag-filters "Key=$DRILL_TAG_KEY,Values=$DRILL_TAG_VALUE" --query 'length(ResourceTagMappingList)' --output text)
[ "$left" = "0" ] || die "$left tagged drill resources already exist; run scripts/verify-teardown.sh"
ev "RESULT preflight: PASS"
