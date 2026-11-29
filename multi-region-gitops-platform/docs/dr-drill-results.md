# DR drill results (local two-region fleet, 2026-11-29, times in CST / America/Resolute)

**Setup.**

* One Argo CD (mgmt cluster) manages `region-east` and `region-west`
  (k3s v1.37.2 in Docker).
* Tenants `alpha` and `beta` run web active-active in both regions.
  The stateful `ledger` (tenant-alpha) runs active-passive: a writer
  appends `seq epoch_ms iso region` every 2 s to a PVC.
* Velero 1.18.2 (kopia FS backup) runs `@every 1m` to the shared MinIO
  bucket `velero-fleet`.
* HAProxy is the global entry on 127.0.0.1:8081/8082/8083.
* A probe sampled all three endpoints every ~0.5 s (10,134 samples).
* Raw evidence is in [proofs/](proofs/).

**Definitions.**

* RTO = T0 (region killed) → first correct ledger read through the
  global entry.
* RPO = timestamp of the last ledger record a client read before T0 −
  timestamp of the last record in the restored data. The ledger record
  timestamps come from the writer clock; they are not probe times.

## Summary

| | Drill 1: east → west (first run, unscripted) | Drill 2: west → east (runbook + `dr-restore.sh`) |
|---|---|---|
| Stateless web failover | 0 failed samples (alpha/beta on west from the first post-kill sample, +0.1 s) | 1 failed sample per tenant (502 at T0+0.12 s), next sample OK |
| Backup used | `tenant-stateful-20261129081832` (taken 08:18:32Z) | `tenant-stateful-20261129084157` (taken 08:41:57Z) |
| Restore duration | 8.3 s (3rd attempt) | 8.5 s (Restore created → pod Ready) |
| **RTO (stateful)** | **12 min 40.4 s** (02:19:03.411 → 02:31:43.771) | **40.4 s** (02:42:26.895 → 02:43:07.248) |
| **RPO (stateful)** | **30 s**: last read #944 @08:19:02Z, restored up to #929 @08:18:32Z (15 records lost) | **26 s**: last read #1249 @08:42:24Z, restored up to #1236 @08:41:58Z (13 records lost) |
| GitOps move (`primaryRegion`) | e4f41b1 pushed 02:32:00 → `ledger-region-west` Synced/Healthy 02:35:38 (3 min 38 s, ApplicationSet requeue) | 5c53747 pushed 02:43:28 → `ledger-region-east` Synced/Healthy 02:47:03 (3 min 35 s) |
| Old region recovery | east API ready 02:37:18 → stale ledger pruned 02:37:52 (34 s), 0 ledger reads served by it | west API ready 02:47:12 → stale ledger pruned 02:47:51 (39 s), 0 ledger reads served by it |

### Why drill 1's RTO is 12 minutes

Drill 1 is the honest first run. About 12 of its 12.7 minutes went on two
restore defects that only show up during a real cross-region restore:

1. **Restore 1, created 02:19:46.** The restored PVC stayed `Pending`
   because it was bound by name to east's PV (`pvc-b56e…`). That PV was
   not in the label-selected backup and does not exist in west.
2. **Restore 2, created 02:22:12.** It used a resource modifier that
   removed `volumeName` and three binding annotations. The annotations
   were absent, the JSON-patch op failed, and Velero skipped the whole
   rule. The claim stayed `Pending`. This restore was also queued
   behind the stuck restore 1 until the velero Deployment was restarted.
3. **Restore 3, created 02:31:32.** With a `volumeName`-only modifier it
   completed in 8.3 s, and the ledger was readable 2.5 s later.

Both fixes went into git (fdbcec1: the modifier ConfigMap in every region
through the `mrgp-velero` ApplicationSet, plus the global-entry fence)
and into `scripts/dr-restore.sh` (5c53747). Drill 2 then ran the fixed
procedure in the opposite direction. Of its 40.4 s RTO, 30 s was a
deliberate wait for the survivor's backup catalogue sync
(`backupSyncPeriod: 30s`); the restore itself took 8.5 s.

### Fencing check

In both drills, the recovered old region restarted its stale ledger pod
from its own etcd. In drill 1 it was observed Running for about 3 s
before Argo CD (finalizer on the old `ledger-<region>` Application)
deleted it.

The global entry had been switched to make the survivor the primary
server, with the old region as `backup`. So the stale writer served
**0** reads (`proofs/drill1-after-failover.txt`,
`proofs/drill2-after-failback.txt`, `proofs/global-entry-probe.txt`).

During recovery there was 1 web timeout (tenant-beta at 02:38:32, while
east rejoined the round robin) in drill 1 and 0 in drill 2.

### Data seam (as served after drill 2)

```
1236 1795941718000 2026-11-29T08:41:58Z region-west   <- last record in backup 084157
1237 1795941784000 2026-11-29T08:43:04Z region-west   <- restored writer resumes (in region-east, before Argo relabels it)
...
1406 1795942128000 2026-11-29T08:48:48Z region-east   <- after the GitOps move
```

Drill 1's seam is the same shape (`929 … 08:18:32Z` → `930 … 08:31:40Z`).
Sequence numbers 930–944 were therefore issued twice, once by east
before T0 (lost) and once after the restore. See the runbook's "Known
limits".

## What this does and does not prove

* **Proven locally.**
  * ApplicationSet fan-out over clusters × tenants.
  * Git-driven placement of the stateful tier, including pruning on a
    returning region.
  * Cross-region Velero restore from a shared bucket.
  * Health-checked global entry behaviour.
  * RTO/RPO for this backup interval.
* **Not proven.**
  * Cloud networking, DNS TTLs, Front Door / Route 53 behaviour, and
    managed-disk or bucket replication lag. The cloud IaC is validated,
    not applied.
  * NetworkPolicy enforcement (local kernel gap, see the README).
  * Restore at real data volumes; the ledger is a few KB, so the 8 s
    restore is mostly control-plane time.
