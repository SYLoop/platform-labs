#!/usr/bin/env bash
# Run the azure-pipelines.yml stages in order on this host, with the same
# scripts the pipeline calls, and keep per-stage logs and timings:
#   scripts/pipeline-local.sh [--skip-build]
# Run id: BUILD_BUILDID if set, else local-<UTC timestamp>. Logs and the run
# summary: reports/pipeline/<run id>/
set -uo pipefail
cd "$(dirname "$0")/.."
. scripts/env.sh
export BUILD_BUILDID="${BUILD_BUILDID:-local$(date -u +%m%d%H%M)}"
run="reports/pipeline/${BUILD_BUILDID}"; mkdir -p "$run"
skip_build=0; [[ "${1:-}" == --skip-build ]] && skip_build=1
declare -a names results secs
stage() {
  local name="$1"; shift
  local s=$(date +%s); echo "=== stage ${name} ($(date -u +%T)Z)"
  "$@" > "$run/${name}.log" 2>&1; local rc=$?
  local d=$(( $(date +%s) - s ))
  names+=("$name"); secs+=("$d"); results+=("$([[ $rc -eq 0 ]] && echo succeeded || echo failed)")
  echo "    ${name}: ${results[-1]} in ${d}s (log: $run/${name}.log)"
  return $rc
}
ok=1
stage Validate scripts/stage-validate.sh || ok=0
[[ $ok -eq 1 ]] && { stage SecurityScan scripts/stage-securityscan.sh main || ok=0; }
if [[ $ok -eq 1 ]]; then
  if [[ $skip_build -eq 1 ]]; then names+=(BuildImages); secs+=(0); results+=(skipped)
  else stage BuildImages bash -c 'scripts/build-image.sh ubuntu && scripts/build-image.sh windows' || ok=0; fi
fi
[[ $ok -eq 1 ]] && { stage SmokeTest scripts/stage-smoketest.sh all || ok=0; }
[[ $ok -eq 1 ]] && { stage Publish scripts/stage-publish.sh --run "$BUILD_BUILDID" || ok=0; }
python3 - "$run/summary.json" "$BUILD_BUILDID" "$(git rev-parse HEAD)" "${names[*]}" "${results[*]}" "${secs[*]}" <<'PY'
import json, sys, datetime
p, rid, sha, n, r, s = sys.argv[1:]
stages = [{"stage": a, "result": b, "seconds": int(c)} for a, b, c in zip(n.split(), r.split(), s.split())]
json.dump({"run": rid, "commit": sha, "runner": "scripts/pipeline-local.sh (same stage scripts as azure-pipelines.yml)",
           "result": "succeeded" if stages and all(x["result"] in ("succeeded", "skipped") for x in stages) and len(stages) == 5 else "failed",
           "stages": stages, "finished_at": datetime.datetime.now(datetime.timezone.utc).isoformat(timespec="seconds")},
          open(p, "w"), indent=2)
print(open(p).read())
PY
[[ $ok -eq 1 ]]
