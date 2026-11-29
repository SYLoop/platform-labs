# DR runbook: regional failover

This runbook was written from two executed drills on the local fleet
(results: [dr-drill-results.md](dr-drill-results.md)). Each step names
its cloud equivalent. Times are what the drills measured.

**Scope.** One region is lost (cluster, nodes or network). Stateless
tenant web apps are active-active and need no action. The stateful tier
(the `ledger` demo service, standing in for any tenant database) is
active-passive. It moves by restoring the latest fleet backup into the
surviving region and repointing GitOps.

**Targets.** Stateless: no failed user requests beyond one health-check
interval. Stateful: RPO is at most the backup interval plus the write
time (1 min schedule, measured 26–30 s). RTO is under 1 min when this
runbook is followed (measured 40 s).

## 0. Preconditions (check weekly, not during the incident)

* `kubectl -n velero get backupstoragelocations` shows `Available` in
  **every** region. All regions share one location, so the survivor
  already sees the dead region's backups after one `backupSyncPeriod`
  (30 s).
* `kubectl -n velero get backups` in the standby region lists recent
  `Completed` backups of the stateful tier (one per minute).
* The ConfigMap `velero/dr-restore-modifiers` exists in every region.
  Argo CD manages it through the `mrgp-velero` ApplicationSet.
* In the global entry, the stateful backend's **primary** server is the
  region in `deploy/failover/primary.yaml`. Every other region is
  marked `backup`.

## 1. Detect and declare (0–5 s)

* The global entry marks the region down after `fall 2` × `inter 1s`.
  Web traffic is already flowing to the survivor: in drill 1, 0 failed
  samples; in drill 2, 1 failed sample per tenant in the first 0.12 s.
* The stateful endpoint returns 502/503 because there is no healthy
  primary and the backup region has no copy yet.
* Declare the failover when the region is unreachable from Argo CD (the
  cluster connection fails) **and** from the global entry. Do not fail
  over on a single signal.
* Cloud: Front Door / Route 53 health checks, plus Argo CD cluster
  connection state, alert.

## 2. Wait for the backup catalogue (≤ 30 s)

The survivor learns about backups the dead region wrote within one
`backupSyncPeriod`:

```
kubectl --kubeconfig <survivor> -n velero get backups.velero.io \
  --sort-by=.status.startTimestamp | tail -3
```

Drill 2 waited a fixed 30 s here; that wait was most of its RTO.
Restoring an older backup right away is a valid trade (a lower RTO for
a higher RPO). Decide this before the incident, not during it.

## 3. Restore the stateful tier into the survivor (≈ 10 s)

```
KUBECONFIG=<survivor> multi-region-gitops-platform/scripts/dr-restore.sh
```

The script picks the newest `Completed` backup, creates a Velero
`Restore` limited to `tenant-alpha`, `app.kubernetes.io/name=ledger`,
`existingResourcePolicy: none`, with `resourceModifier:
dr-restore-modifiers`. It then waits for `Completed` and for the pod to
be Ready. Drill 2 took 8.5 s from start to pod Ready.

Two lessons came out of drill 1. The script exists because of them:

1. **The restored PVC stays Pending.** The PVC came back bound to the
   dead region's PV name, and that PV is not in a label-selected backup
   and does not exist in the survivor. The modifier removes
   `/spec/volumeName`, so the claim gets a fresh local volume and kopia
   refills it.
2. **One failing JSON-patch op skips the whole modifier rule.** Removing
   absent annotations made Velero silently drop the rule. Only patch
   paths that always exist.

If a restore hangs, delete the Restore and its restored objects. If the
Restore is stuck `InProgress`, restart the velero Deployment so it is
marked failed, then rerun the script. Velero processes restores one at
a time, so a stuck one blocks the next.

The global entry starts serving the stateful endpoint from the survivor
**as soon as the pod is Ready**, because the survivor is the `backup`
server. **RTO ends here.**

## 4. Make the move permanent in git (minutes, not on the RTO path)

1. Fence the global entry. Make the survivor the primary and the dead
   region `backup` in `global-entry/haproxy.cfg`, then reload with
   `docker kill -s HUP multi-region-global-entry-haproxy-1`. Without
   this, a recovering old region would win traffic back as the primary
   server before Argo CD has removed its stale copy (split brain).
   Cloud: change the Front Door origin priority or the Route 53 primary
   record.
2. Set `primaryRegion: <survivor>` in `deploy/failover/primary.yaml`,
   then commit and push (`git pull --rebase`, never force-push).
3. The ApplicationSet requeues within about 3 min and creates
   `ledger-<survivor>` and `backup-schedule-<survivor>`. Argo adopts the
   restored objects. The pod restarts once with the survivor's region
   label and continues the sequence. Backups resume from the survivor
   within 1 min.
4. `ledger-<dead region>` gets a deletionTimestamp, but its finalizer
   waits because the cluster is unreachable. This is expected.

## 5. Recover the failed region

1. Bring the region back (in the drill: `docker start region-<x>`).
2. Argo CD reconnects and prunes the stale stateful copy. Drill 1
   measured 34 s from API ready to Application gone. The stale pod ran
   for about 3 s and wrote only to its own local volume; it served
   **0** requests because it was `backup` in the global entry.
3. Stateless apps in the recovered region become healthy again and
   rejoin the round robin automatically.
4. Failback is the same runbook in the other direction. Drill 2 was
   exactly that.

## Known limits and follow-ups

* **Sequence reuse.** The restored writer resumes from the last backed-up
  sequence number. In drill 1, records 930–944 written by east after the
  last backup were lost, and the new writer reissued numbers 930+ with
  new timestamps. Real services need a fencing epoch (region plus
  failover generation) or a replicated log, not only backups. Backups
  bound the RPO; they do not remove it.
* **The RPO floor is the schedule.** The schedule here is 1 min. For
  lower RPO, use database-native async replication across regions
  (Azure geo-replicas, Aurora Global Database) and keep Velero for
  configuration and volumes.
* **The 30 s sync wait** can be removed by triggering a catalogue sync
  (`velero backup-location get` or restarting the server) or by
  restoring the newest locally visible backup.
* **NetworkPolicies are not enforced locally** (kernel gap, see the
  README). Isolation in a real region depends on the Cilium / VPC CNI
  dataplane.
