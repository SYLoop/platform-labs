#!/usr/bin/env bash
# Mocked tests for the drill scripts: `aws` is a stub (tests/stubs/aws),
# nothing touches a network or an account. Prints one line per test.
set -uo pipefail
cd "$(dirname "$0")/.." || exit 1
export PATH="$PWD/tests/stubs:$PATH"
export EVIDENCE_DIR; EVIDENCE_DIR=$(mktemp -d); export STUB_LOG="$EVIDENCE_DIR/aws-calls.log"
pass=0; fail=0
t() { # t <name> <expected-rc> <cmd...>
  local name=$1 want=$2; shift 2
  : >"$STUB_LOG"
  out=$("$@" 2>&1); rc=$?
  if [ "$rc" -eq "$want" ]; then pass=$((pass+1)); echo "ok   - $name (rc=$rc)"; else fail=$((fail+1)); echo "FAIL - $name (rc=$rc, want $want)"; echo "$out" | tail -5; fi
  LAST=$out
}
has() { if grep -q -- "$2" <<<"$LAST"; then pass=$((pass+1)); echo "ok   - $1"; else fail=$((fail+1)); echo "FAIL - $1 (missing: $2)"; fi; }
hasnt() { if grep -q -- "$2" <<<"$LAST"; then fail=$((fail+1)); echo "FAIL - $1 (unexpected: $2)"; else pass=$((pass+1)); echo "ok   - $1"; fi; }

# need() checks for tools the preflight uses; provide trivial stand-ins.
for b in kubectl helm; do [ -x "tests/stubs/$b" ] || printf '#!/usr/bin/env bash\nexit 0\n' >"tests/stubs/$b"; chmod +x "tests/stubs/$b"; done
chmod +x tests/stubs/aws tests/stubs/tofu

t "preflight passes: right account, budget headroom"       0 scripts/preflight.sh
has "preflight prints budget line" 'limit 100'
STUB_ACCOUNT=111111111111 t "preflight refuses the wrong account" 1 scripts/preflight.sh
has "wrong-account message names both ids" 'is not the drill account 682420200839'
STUB_SPEND=97 t "preflight refuses when budget headroom < estimate" 1 scripts/preflight.sh
STUB_TAGGED=3 t "preflight refuses when drill resources already exist" 1 scripts/preflight.sh

t "apply.sh --dry-run prints the steps and applies nothing" 0 scripts/apply.sh --dry-run
has "dry-run lists tofu plan" 'tofu plan -out drill.plan'
t "teardown.sh without --yes deletes nothing" 0 scripts/teardown.sh
if [ ! -s "$STUB_LOG" ]; then pass=$((pass+1)); echo "ok   - teardown without --yes made no aws call"; else fail=$((fail+1)); echo "FAIL - teardown without --yes called aws"; fi
t "drill-node-failure.sh without --yes only describes" 0 scripts/drill-node-failure.sh

t "verify-teardown: clean account -> CLEAN, rc 0" 0 scripts/verify-teardown.sh
has "all classes reported clean" 'RESULT teardown-verification: CLEAN'
n=$(grep -c ' CLEAN  ' "$EVIDENCE_DIR/run.log"); echo "info - $n residual classes checked"
if [ "$n" -ge 18 ]; then pass=$((pass+1)); echo "ok   - at least 18 residual classes checked"; else fail=$((fail+1)); echo "FAIL - only $n classes"; fi
STUB_EBS=1 t "verify-teardown: leftover EBS volume -> rc 1" 1 scripts/verify-teardown.sh
has "names the EBS residual" 'RESIDUAL EBS volumes'
STUB_ALB=1 STUB_TAGGED=1 t "verify-teardown: leftover ALB + tagged resource -> rc 1" 1 scripts/verify-teardown.sh
has "names the ALB residual" 'RESIDUAL load balancers'
has "names the catch-all residual" 'RESIDUAL tagged resources'
# read-only guarantee
mut=$(grep -Ec '^(ec2 (terminate|delete|create|modify|run|release|detach)|eks (delete|create)|elbv2 (delete|create)|iam (delete|create|put|attach)|s3 (rm|rb)|s3api (delete|put))' "$STUB_LOG" || true)
if [ "$mut" -eq 0 ]; then pass=$((pass+1)); echo "ok   - verify-teardown made 0 mutating aws calls"; else fail=$((fail+1)); echo "FAIL - $mut mutating calls"; fi

echo "----"; echo "passed=$pass failed=$fail"
rm -rf "$EVIDENCE_DIR"
[ "$fail" -eq 0 ]
