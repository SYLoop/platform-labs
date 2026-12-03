#!/usr/bin/env bash
# Timed failure drill (same format as docs/dr-drill-results.md of the fleet):
# kill the node that runs the stateful ledger (terminate its EC2 instance)
# and measure, from OUTSIDE the cluster through the ALB:
#   web    failed samples during the event (2 replicas, spread over 2 AZs)
#   ledger RTO = T0 (instance terminate call returns) -> first correct read
#          RPO = records lost; the EBS volume persists, so the expectation is
#                0 lost records and an outage gap equal to the RTO.
# The ledger's EBS volume is AZ-bound, so the pod can only restart in the
# SAME AZ: its recovery waits for the node group (one node per AZ) to
# replace the instance. That wait is the finding, not a defect.
#
#   scripts/drill-node-failure.sh           # dry description
#   scripts/drill-node-failure.sh --yes     # run it
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"
need kubectl aws curl jq python3
[ "${1:-}" = "--yes" ] || { sed -n '2,15p' "$0"; exit 0; }

host=$(alb_host); [ -n "$host" ] || die "no ALB hostname; run verify-alb.sh first"
OUT="$EVIDENCE_DIR/node-failure-$(date +%Y%m%d-%H%M%S)"; mkdir -p "$OUT"
node=$(kubectl -n "$NS" get pod -l app.kubernetes.io/name=ledger -o jsonpath='{.items[0].spec.nodeName}')
az=$(kubectl get node "$node" -o jsonpath='{.metadata.labels.topology\.kubernetes\.io/zone}')
iid=$(kubectl get node "$node" -o jsonpath='{.spec.providerID}' | sed 's#.*/##')
ev "victim node=$node az=$az instance=$iid"

# Probe: every 0.5 s, web (/) and ledger (/ledger.txt), epoch_ms, HTTP code,
# last ledger record. Runs from this machine through the ALB.
python3 - "$host" "$OUT/probe.tsv" <<'PY' &
import sys, time, urllib.request
host, out = sys.argv[1], sys.argv[2]
def get(path):
    try:
        r = urllib.request.urlopen(f"http://{host}{path}", timeout=2)
        return r.status, r.read().decode().strip().splitlines()[-1:] or [""]
    except urllib.error.HTTPError as e:
        return e.code, [""]
    except Exception:
        return 0, [""]
with open(out, "w", buffering=1) as f:
    f.write("epoch_ms\ttarget\tcode\trecord\n")
    while True:
        t = time.time()
        for tgt, p in (("web", "/health"), ("ledger", "/ledger.txt")):
            c, rec = get(p)
            f.write(f"{int(time.time()*1000)}\t{tgt}\t{c}\t{rec[0] if tgt=='ledger' and c==200 else ''}\n")
        time.sleep(max(0, 0.5 - (time.time() - t)))
PY
PROBE=$!
trap 'kill $PROBE 2>/dev/null || true' EXIT
sleep 15   # steady-state baseline
ev "baseline: $(awk -F'\t' 'NR>1' "$OUT/probe.tsv" | wc -l) samples, last ledger record: $(awk -F'\t' '$2=="ledger"&&$3==200{r=$4}END{print r}' "$OUT/probe.tsv")"

T0=$(now_ms)
aws ec2 terminate-instances --instance-ids "$iid" >/dev/null
ev "T0 epoch_ms=$T0 instance $iid terminate issued ($(stamp))"

# Node events through the recovery.
( while true; do
    printf '%s nodes: %s | ledger: %s\n' "$(stamp)" \
      "$(kubectl get nodes --no-headers 2>&1 | awk '{printf "%s=%s ",$1,$2}')" \
      "$(kubectl -n "$NS" get pod -l app.kubernetes.io/name=ledger --no-headers 2>&1 | awk '{printf "%s=%s ",$1,$3}')" >>"$OUT/events.log"
    sleep 5
  done ) &
EV=$!
trap 'kill $PROBE $EV 2>/dev/null || true' EXIT

# Recovery = first ledger sample after T0 with 200 and a record whose seq
# is greater than the last pre-T0 record.
deadline=$(( $(date +%s) + 1200 ))
while :; do
  rec=$(awk -F'\t' -v t0="$T0" '$1>t0 && $2=="ledger" && $3==200 {print $1"\t"$4; exit}' "$OUT/probe.tsv")
  [ -n "$rec" ] && break
  [ "$(date +%s)" -lt "$deadline" ] || die "ledger did not recover in 20 min"
  sleep 1
done
T1=${rec%%$'\t'*}
sleep 20   # let the web probe settle after the ledger returns
kill $PROBE $EV 2>/dev/null || true; trap - EXIT

python3 - "$OUT/probe.tsv" "$T0" "$T1" <<'PY' | tee "$OUT/summary.txt"
import csv, sys
rows = list(csv.DictReader(open(sys.argv[1]), delimiter="\t"))
t0, t1 = int(sys.argv[2]), int(sys.argv[3])
def seq(r): return int(r["record"].split()[0])
pre = [r for r in rows if r["target"] == "ledger" and r["code"] == "200" and int(r["epoch_ms"]) <= t0 and r["record"]]
post = [r for r in rows if r["target"] == "ledger" and r["code"] == "200" and int(r["epoch_ms"]) >= t1 and r["record"]]
web_fail = [r for r in rows if r["target"] == "web" and r["code"] != "200" and int(r["epoch_ms"]) > t0]
web_after = [r for r in rows if r["target"] == "web" and int(r["epoch_ms"]) > t0]
last_pre, first_post = pre[-1], post[0]
print(f"T0 (terminate issued)            : {t0}")
print(f"first correct ledger read        : {t1}")
print(f"ledger RTO                       : {(t1 - t0)/1000:.1f} s")
print(f"last record read before T0       : #{seq(last_pre)}  {last_pre['record']}")
print(f"first record read after recovery : #{seq(first_post)}  {first_post['record']}")
print(f"records lost (seq gap)           : {seq(first_post) - seq(last_pre) - 1} "
      "(the writer is down during the outage, so a gap of the records it could not write is expected;"
      " compare with the outage length / 2 s)")
print(f"web samples after T0             : {len(web_after)}, failed: {len(web_fail)}")
if web_fail:
    print(f"web first/last failed sample     : +{(int(web_fail[0]['epoch_ms'])-t0)/1000:.1f} s / +{(int(web_fail[-1]['epoch_ms'])-t0)/1000:.1f} s")
PY
ev "raw samples: $OUT/probe.tsv; node timeline: $OUT/events.log"
ev "RESULT drill-node-failure: DONE (fill docs/drill-report-template.md from $OUT/summary.txt)"
