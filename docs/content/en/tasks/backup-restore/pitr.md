---
title: "Point-in-time recovery"
linkTitle: "PITR"
weight: 5
description: Archive Cassandra commitlogs with Medusa and restore to a point in time.
---

Point-in-time recovery (PITR) restores a Cassandra datacenter from Medusa backups and replays archived commitlogs up to a timestamp. Take new base backups after enabling archiving. Medusa selects a base backup for each source node, and those backups can differ.

## Before you start

PITR requires [Medusa v0.32.0](https://github.com/thelastpickle/cassandra-medusa/releases/tag/v0.32.0) or later. Helm and Kustomize installations default to `k8ssandra/medusa:0.32.0`. If your cluster overrides the image with an older tag, update `spec.medusa.containerImage.tag` before enabling PITR. Review the [known limitations](#known-limitations) before using PITR.

Configure Medusa and its storage credentials as described in [Deploying Medusa]({{< relref "_index.md#deploying-medusa" >}}). Run commands in the namespace of the resource they address. In a multi-cluster deployment, edit the `K8ssandraCluster` on the control plane and create restore jobs on the data plane hosting the target `CassandraDatacenter`.

## Enable archiving

Add `spec.medusa.pitr` to your `K8ssandraCluster`. This example uses a two-node datacenter named `dc1` in Cassandra. Its Kubernetes `CassandraDatacenter` object is named `source-dc1`. Adapt the storage settings to your environment and configure a PITR-capable Medusa image before enabling archiving.

```yaml
apiVersion: k8ssandra.io/v1alpha1
kind: K8ssandraCluster
metadata:
  name: pitr-source
spec:
  cassandra:
    serverVersion: 4.1.8
    datacenters:
      - metadata:
          name: source-dc1
        datacenterName: dc1
        size: 2
        racks:
          - name: rack1
        storageConfig:
          cassandraDataVolumeClaimSpec:
            storageClassName: standard
            accessModes: [ReadWriteOnce]
            resources:
              requests:
                storage: 5Gi
  medusa:
    storageProperties:
      storageProvider: s3_compatible
      bucketName: k8ssandra-medusa
      prefix: pitr-source
      storageSecretRef:
        name: medusa-bucket-key
      host: silo-service.silo.svc.cluster.local
      port: 9000
      secure: false
    pitr:
      enabled: true
      archiveIntervalSeconds: 60
      spoolDir: /var/lib/cassandra/commitlog_spool_dir
```

| Key | Default | Purpose |
| --- | --- | --- |
| `enabled` | `false` | Archive Cassandra commitlogs on the datacenter's nodes. |
| `archiveIntervalSeconds` | Medusa's default of 60 seconds | Time between archive runs. |
| `spoolDir` | Medusa's default of `/var/lib/cassandra/commitlog_spool_dir` | Queue for sealed commitlog segments. Use the same filesystem as Cassandra's commitlog directory. |

Medusa uses its own defaults for the staging directory and restore grace period. The operator exposes neither setting.

Any change to `spec.medusa.pitr` rolls the Cassandra pods, including setting `enabled: false` or removing the block. The operator updates the pod template annotation `k8ssandra.io/medusa-pitr-hash`. cass-operator rolls the pods rack by rack under its existing rules. PITR adds no PodDisruptionBudget. With archiving enabled, each pod stop also waits for the spool to upload. Allow for longer rolling restarts. The operator sets a minimum pod termination grace period of `120 + 2 × archiveIntervalSeconds` seconds, or 240 seconds with the default archive interval. It preserves any larger value already set on the pod template.

When disabling archiving, a terminating pod can still have the original hook while its Medusa sidecar has already reloaded the disabled configuration. It can use the full previous grace period and leave segments in the spool.

After the pods are ready, [take a backup]({{< relref "_index.md#creating-a-backup" >}}) with PITR enabled. A backup taken before archiving was enabled cannot serve as a PITR base.

## Check archiving by hand

The operator shows no archiving health. Check a pod's spool and sidecar logs directly. Set `pod` to the Cassandra pod name and adjust the path if you changed `spoolDir`.

```sh
kubectl exec "$pod" -c medusa -- ls -la /var/lib/cassandra/commitlog_spool_dir
kubectl logs "$pod" -c medusa
```

- Medusa normally drains queued segments on the next archive tick. An idle node's spool can be empty between ticks. Under load it is rarely empty. A file older than two archive intervals means uploads are behind or failing.
- As Cassandra seals segments, objects accumulate under `<prefix>/<node>/commitlogs/` in object storage. List that prefix for each node.
- The `medusa` container logs each upload batch at INFO and upload failures at ERROR.
- Check pod events for `FailedPreStopHook` on the `medusa` container. Use the container field to distinguish it from the `cassandra` drain hook, which uses the same event reason. Also check the termination timeline and storage because a hook that reaches the grace period can leave no warning event.
- Medusa exposes the `GetCommitLogArchiveStatus` gRPC method on the sidecar for direct use. The operator never calls it.

## Restore in place

Check that every Medusa sidecar is healthy and can upload before starting. The operator does not check sidecar health before stopping the datacenter. The base backups must have been taken with `pitr.enabled: true`.

Use the name of the target `CassandraDatacenter` object for `cassandraDatacenter`. Replace the example timestamp with your recovery point. Use a quoted ISO 8601 timestamp in UTC in RFC3339 format, or a quoted Unix epoch seconds value such as `"1721046600.5"`. RFC3339 offsets are accepted and interpreted in UTC. Cassandra replays to millisecond precision.

```yaml
apiVersion: medusa.k8ssandra.io/v1alpha1
kind: MedusaRestoreJob
metadata:
  name: restore-in-place
spec:
  cassandraDatacenter: source-dc1
  targetTimestamp: "2024-07-15T12:30:00Z"
```

Set exactly one of `backup` and `targetTimestamp`. The validating webhook rejects both fields together and rejects a job with neither. A PITR job never falls back to a backup restore.

The operator prepares the restore before stopping the datacenter. It stops the datacenter as it does for a backup restore. cass-operator drains each Cassandra node. The Medusa `preStop` hook waits for Cassandra to exit and then waits for the spool to empty before the pod is removed. The operator has no additional wait for uploads. In particular, `status.datacenterStopped` can be set while the old pods are still terminating.

Each pod can take up to its configured termination grace period to stop. PITR sets the minimum described in [Enable archiving](#enable-archiving). At the grace limit the kubelet can kill the Medusa container while the hook is still waiting. See [Recover after a failed termination hook](#recover-after-a-failed-termination-hook).

Watch the job and the datacenter. After the datacenter is back to `Ready`, a successful job sets `status.finishTime` and has an empty `status.message`. A terminal preparation failure also sets `status.finishTime` and includes an error message. Check the restored data before reopening the datacenter to traffic.

```sh
kubectl get medusarestorejob restore-in-place -w
kubectl get cassandradatacenter source-dc1 \
  -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}{"\t"}{.status.cassandraOperatorProgress}{"\n"}'
```

Before accepting either kind of PITR restore, check Cassandra container restart counts and datacenter events from the restore window. If Cassandra restarted or a pod was recreated during replay and the archive is intact, retry the same timestamp with a new job. See the [Medusa replay failure runbook](https://github.com/thelastpickle/cassandra-medusa/blob/v0.32.0/docs/Point-in-Time-Recovery.md#runbook-pitr-replay-failure).

## Restore out of place

Create a separate `K8ssandraCluster` with a different Cassandra cluster name so its pod names differ from the source's. Keep the Cassandra datacenter name, rack names and node count per rack identical. The Kubernetes `CassandraDatacenter` object name can differ. For example, start with the cluster manifest above, change `metadata.name` to `pitr-target` and the datacenter's `metadata.name` to `target-dc1`, keep `datacenterName: dc1`, and omit the `pitr` block.

Set the target's `spec.medusa.storageProperties.prefix` to the source's prefix. If the source omits the prefix, its `K8ssandraCluster.metadata.name` is the default. In this example the target explicitly uses `pitr-source` and can read the same bucket. The source base backups must have been taken with `pitr.enabled: true`.

The target can replay with archiving disabled. Its Medusa container has no PITR `preStop` hook unless archiving is enabled on the target itself, in which case the hook drains the target's own spool.

```yaml
apiVersion: medusa.k8ssandra.io/v1alpha1
kind: MedusaRestoreJob
metadata:
  name: restore-out-of-place
spec:
  cassandraDatacenter: target-dc1
  targetTimestamp: "2024-07-15T12:30:00Z"
```

With `in_place: false`, Medusa uses the rack-by-rack mapping to read the corresponding source node's base backup and archived segments for each target pod.

## Fix a restore that does not finish

Once the restore controller reaches its readiness check, it can set this notice in `status.message` if more than 60 minutes have passed since it stopped the datacenter. The job continues to reconcile, and a healthy restore of large nodes can show the same notice.

> datacenter source-dc1 is not ready for 60 minutes since the restore stopped it; the PITR restore may be stuck. Check the medusa-restore initContainer log and the server-system-logger of the pods that are not ready.

Check logs and events when the datacenter stays unready. If cass-operator keeps the datacenter in `Updating`, the restore controller can keep waiting for the update and leave `status.message` empty.

In a replay failure, Cassandra can exit and the kubelet can restart its container. cass-operator can then recreate the pod, about a minute after the failure. Look for warnings with `DeletingStuckPod` as the event reason or action on the `CassandraDatacenter`, and an increasing container restart count before recreation. Read the Cassandra log while the affected pod is up.

```sh
kubectl logs -f "$pod" -c server-system-logger
```

Look for `CommitLogReplayException` or `CommitLogReadException` naming a damaged commitlog segment. Save the failed job's status, including the per-source-node base backup names in `status.restoreMapping.pitr.node_backups`. If they differ, start with the oldest and confirm it is available for the entire datacenter.

Delete the superseded job if it is still unfinished. Two active restore jobs can issue competing start and stop requests for the same datacenter.

To [restore a base backup]({{< relref "_index.md#restoring-a-backup" >}}) with `backup`, first confirm that the named `MedusaBackup` exists on the target data plane in the restore job's namespace. If it is missing, [sync backups from storage]({{< relref "_index.md#synchronizing-medusabackup-objects-with-a-medusa-storage-backend-s3-gcs-etc" >}}) and wait for the backup object to appear. You can also retry PITR with an earlier `targetTimestamp`. The new job stops the datacenter, interrupting the pod recreation cycle. See the [Medusa replay failure runbook](https://github.com/thelastpickle/cassandra-medusa/blob/v0.32.0/docs/Point-in-Time-Recovery.md#runbook-pitr-replay-failure).

## Recover after a failed termination hook

If the pod stops with segments still in its spool during an in-place restore, the new sidecar can upload them from the persistent volume after the restore init container has selected the replay inputs. Those segments are missing from replay even if they reach storage before the job finishes. Check `FailedPreStopHook` warnings for the `medusa` container, upload errors and which objects arrived after the replacement pod started. Accept the gap or create a new `MedusaRestoreJob` with an earlier `targetTimestamp` that the archive covers.

```sh
kubectl get events --field-selector reason=FailedPreStopHook \
  -o custom-columns=POD:.involvedObject.name,CONTAINER:.involvedObject.fieldPath,MESSAGE:.message
```

If only the Medusa container restarts and Cassandra keeps running, the hook waits for the Cassandra management API to exit and can consume the whole termination grace period available to the container.

## Alerting

The operator ships no PITR alert rules or dashboards. It exposes no archiving health and emits no archiver metrics of its own. If you enable Vector and PITR, Vector can forward Medusa's own metrics through the `cassandra_metrics` pipeline to your configured sink. The operator configures Medusa's endpoint and uses port 9500 by default. To change it, set `spec.medusa.serviceProperties.metricsPort`.

Use your own tooling to alert on these conditions.

- A `FailedPreStopHook` event for the `medusa` container on a pod with archiving enabled.
- Archiver ERROR logs for more than three archive intervals.
- A restore job with `status.startTime` set and `status.finishTime` unset while the datacenter stays unready longer than a normal restart.
- If you send Vector metrics to Prometheus, no archiver progress for more than two intervals. For example, `time() - medusa_commitlog_archiver_last_progress_timestamp_seconds > 2 * medusa_commitlog_archiver_interval_seconds`.
- If you send Vector metrics to Prometheus, increasing archiver errors. For example, `increase(medusa_commitlog_archiver_ticks_total{result="error"}[5m]) > 0`.

| Signal | Where to look | What it means |
| --- | --- | --- |
| `status.message` | `MedusaRestoreJob` on the data plane | Terminal preparation error or the 60-minute notice. |
| `status.finishTime` unset and datacenter unready | Restore job and `CassandraDatacenter` | The restore is still running or replay is failing inside Cassandra. |
| `FailedPreStopHook` | Pod warning events | Check which container emitted it. For `medusa`, check whether segments remained in the spool. |
| Spool file older than two intervals | Spool directory in the `medusa` container | Uploads are behind or failing. |
| Archiver log lines | `medusa` container log | INFO lines report upload batches. ERROR lines report failures. |
| `medusa_commitlog_archiver_*` | Your configured Vector metrics sink | Archiver progress, pending files and upload outcomes. |
| `CommitLogReplayException` or a `CommitLogReadException` naming a segment | `server-system-logger` on the failing pod | Cassandra hit a replay error. |
| `DeletingStuckPod` and rising container restart counts | Datacenter events and pod status | cass-operator is recreating a pod whose Cassandra process cannot start. |

## Upgrade and downgrade

Upgrade the data plane CRDs and operators first, then upgrade the control plane. Check that the Medusa image is v0.32.0 or later before enabling `spec.medusa.pitr` on the control plane. The control plane configures archiving. The data plane needs the updated CRDs and operator to run PITR restores.

Before downgrading, verify both conditions.

1. No `MedusaRestoreJob` with `targetTimestamp` is in progress.
2. On every `K8ssandraCluster`, `spec.medusa.pitr.enabled` is `false` or the `pitr` block is absent. Wait for the resulting pod rolls to finish.

Older CRDs drop fields they do not recognize, including `targetTimestamp` and `spec.medusa.pitr`, on a subsequent write. Existing `MedusaRestoreJob` objects with `spec.backup` set are valid under both sets of CRDs. The schema now makes `backup` optional so either restore mode can be submitted. The webhook enforces exactly one restore selector. A job with only `backup` continues to use the backup restore path.

Clusters that omit `spec.medusa.pitr` get no PITR changes to `medusa.ini` and no pod roll caused by PITR on operator upgrade. A change to the Medusa image can still trigger a roll.

An older Medusa sidecar returns `UNIMPLEMENTED` for `PreparePitrRestore`. The API accepts the job, then the operator fails it before stopping the datacenter with `the Medusa image does not support PITR, upgrade the Medusa image`. Upgrade Medusa before using PITR.

## Unsupported Cassandra settings

Keep both `cassandra.commitlog.ignorereplayerrors=true` (JVM property) and `commit_failure_policy: ignore` (`cassandra.yaml`) off. They can turn replay failures into log messages and let a restore finish with a data gap. The operator does not validate these Cassandra settings.

## Retention

Commitlog archiving copies every mutation to object storage. Deleting a row in Cassandra leaves any archived mutations for that row in object storage until Medusa purges the containing segments. Medusa retains segments needed by the oldest retained PITR-capable backup. It uses that backup's start time as the replay anchor and keeps a safety margin for earlier segments. Size backup retention with this in mind if you have a data-retention obligation. The operator does not change Medusa's retention rules.

## Known limitations

- **Repeated restores of the same datacenter.** A later PITR restore can replay archived segments from a timeline discarded by an earlier restore. Draining the spool does not remove those archived segments. [Operator PITR epic #1830, risk R8](https://github.com/k8ssandra/k8ssandra-operator/issues/1830).
- **Termination at the grace limit.** A pod killed with segments in its spool can leave a replay gap. A replacement sidecar can upload those segments after the restore init container has selected its inputs. The Medusa `FailedPreStopHook` warning can also be absent when a pod or the Medusa container reaches the grace limit. Check sidecar logs and object upload times alongside pod events. [Operator E2E outage scenario #1842](https://github.com/k8ssandra/k8ssandra-operator/issues/1842).
- **Pod recreation during replay.** Medusa v0.32.0 records the restore key before Cassandra completes startup. When the init container runs again with that key, it can clear the replay cutoff while copied commitlogs remain. A subsequent startup can replay mutations past the target and the job can appear successful. [Medusa #1080 discussion](https://github.com/thelastpickle/cassandra-medusa/issues/1080#issuecomment-7202038028).
- **Cassandra restart in the same pod after a restore.** Medusa v0.32.0 leaves the cutoff in the pod's replay configuration. An in-place Cassandra process restart can reuse the old cutoff and discard newer unflushed writes. Replace the pod when restarting a node after PITR. [Medusa #1080](https://github.com/thelastpickle/cassandra-medusa/issues/1080).
- **Download integrity and missing segments.** Medusa v0.32.0 stages the commitlogs it finds in storage without comparing the staged files' sizes or hashes against object metadata or checking for missing segments. A missing segment or a truncated tail on the final segment can leave a data gap even when Cassandra finishes replay and the job reports success. [Medusa v0.32.0 segment staging](https://github.com/thelastpickle/cassandra-medusa/blob/v0.32.0/medusa/pitr_utils.py#L141-L170) and [PITR design §4.10, items 9 and 10](https://github.com/k8ssandra/k8ssandra-operator/blob/9783a7a7f3b9b7bc7ee586bcd00d26698d1cc348/dev-docs/designs/pitr-k8ssandra-operator-design.md#L705-L706).
- **Competing restore jobs.** An unfinished PITR job and a replacement restore job can issue conflicting start and stop requests for the same datacenter. Save the failed job's status and delete it before submitting a replacement. See [Fix a restore that does not finish](#fix-a-restore-that-does-not-finish).
- **Disabling archiving during a pod roll.** Medusa can reload the disabled configuration and stop archiving before the terminating pod's existing hook drains its spool. The pod can use its previous grace period and leave sealed segments queued.
- **Metrics endpoint startup.** Medusa serves metrics when its port is configured. If that port is in use, the sidecar fails to start. Set `spec.medusa.serviceProperties.metricsPort` to an available port.
- **Stuck restore diagnostics.** The job does not identify the Cassandra replay exception or the failing pod. If cass-operator keeps the datacenter's `Updating` condition true while recreating pods, the job can remain unfinished with an empty `status.message` past 60 minutes. Check the [replay failure logs and events](#fix-a-restore-that-does-not-finish). [Operator stuck restore notice #1837](https://github.com/k8ssandra/k8ssandra-operator/issues/1837).

## Triage checklist

1. Read `MedusaRestoreJob.status.message`. A terminal error can indicate an ineligible base backup, a topology mismatch, or an older Medusa image. For `PITR restore to <timestamp> rejected by Medusa`, check the coordinator sidecar log for the specific reason, such as a node with no eligible base backup.
2. Run `kubectl get events --field-selector reason=FailedPreStopHook` in the data plane namespace. Check the event's container and read the affected pod's `medusa` log for upload errors.
3. Check whether the `CassandraDatacenter` is `Ready`. An unset `status.finishTime` with an unready datacenter, warnings with a `DeletingStuckPod` reason or action, and a rising restart count point to a possible replay failure. Check `status.message` for the 60-minute notice.
4. While the affected pod exists, follow the `server-system-logger` log for `CommitLogReplayException` or a `CommitLogReadException` naming a segment. cass-operator can recreate the pod about a minute after failure.
5. Follow the [Medusa replay failure runbook](https://github.com/thelastpickle/cassandra-medusa/blob/v0.32.0/docs/Point-in-Time-Recovery.md#runbook-pitr-replay-failure). Save the old job's status and delete it if it is still unfinished. Retry with an earlier `targetTimestamp` or choose a `backup` from `status.restoreMapping.pitr.node_backups`. For backup-only recovery, start with the oldest eligible base backup and confirm it covers every node. Before submitting the job, check that the named `MedusaBackup` exists on the target data plane in the job's namespace. If it is missing, [sync backups from storage]({{< relref "_index.md#synchronizing-medusabackup-objects-with-a-medusa-storage-backend-s3-gcs-etc" >}}) and wait for the backup object to appear.

Report problems in the [k8ssandra-operator issue tracker](https://github.com/k8ssandra/k8ssandra-operator/issues) under the `medusa` and `pitr` labels.
