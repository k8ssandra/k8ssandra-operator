# Point-in-Time Recovery (PITR) for k8ssandra-operator

- **Status:** Implemented, released in v1.35.0. Needs Medusa v0.32.0 or later.

This document keeps the design of the operator side of PITR and the reasons behind its decisions. It does not describe the implementation. The code is the source of truth for what the operator does. The [PITR user guide](../../docs/content/en/tasks/backup-restore/pitr.md) tells how to operate the feature. If this document and the code disagree, the code is right.

The full pre-implementation design (file map, code listings, test plan, review record) is this file as of tag `v1.35.0`. Section numbers (§) in the tickets of epic #1830 and in the [production readiness spec](pitr-k8ssandra-operator-design-production-readiness.md) refer to that version.

Medusa's side has its own design document, `docs/superpowers/specs/pitr-design-doc.md` in the cassandra-medusa repository.

## Context

The operator already ran Medusa backups and restores. It creates `MedusaBackupJob` and `MedusaRestoreJob` objects, calls the Medusa gRPC sidecar of each pod, and passes `RESTORE_MAPPING` to the `medusa-restore` initContainer. A restore needed a backup name. There was no way to say "restore to 14:23:05 on Tuesday".

Medusa 0.32.0 archives Cassandra commitlog segments continuously. Its `PreparePitrRestore` RPC picks a base backup for each node for a target timestamp. The operator adds four things on top:

1. **Enable archiving** with `spec.medusa.pitr` on the `K8ssandraCluster`.
2. **Run a PITR restore** with `spec.targetTimestamp` on a `MedusaRestoreJob`, in place of a backup name.
3. **Keep the archive complete when a pod stops**, with a `preStop` hook on the `medusa` container.
4. **Route Medusa's metrics** to the user's metrics pipeline through the Vector agent.

The operator is widely deployed, so the feature is additive and opt-in.

## Goals and non-goals

Goals:

- One field enables archiving. No new CRD, no new controller, no new sidecar.
- A PITR restore uses the same `MedusaRestoreJob` object and the same stop, patch and start sequence as a backup restore.
- The operator knows nothing about commitlog internals. It passes a timestamp to Medusa and routes the answer.
- The operator never touches object storage. It talks to Medusa over gRPC only.
- A restore can target a datacenter whose pod names differ from the source (out of place). The Cassandra datacenter name, the rack count and the node count per rack must match. Such a target does not need `pitr.enabled`: it can be a disaster recovery cluster whose source is gone.
- A cluster without `spec.medusa.pitr` and a job without `targetTimestamp` behave as before. The changes that reach them anyway are in [Changes for clusters that do not use PITR](#changes-for-clusters-that-do-not-use-pitr).

Non-goals:

- Cross-datacenter restore. A job targets one `CassandraDatacenter`.
- Cross-topology restore. Commitlog streams are per node and cannot be split or merged.
- Recovery of single tables or keyspaces.
- A target before the first PITR-capable backup. The job fails with an error.
- Ownership of `commitlog_archiving.properties` (Medusa's initContainer owns it) and of the Cassandra start and stop (cass-operator owns them).
- Purge of archived segments. `medusa purge` does it, and the operator already schedules that command.
- Archiving health in the operator. It was cut on 2026-10-27, see [Observability](#observability).
- A timeline floor across repeated restores, see [Known limitations and open items](#known-limitations-and-open-items).

## How a PITR restore runs

1. The job has `targetTimestamp` and no `backup`. The webhook and the reconciler validate the spec.
2. The reconciler calls `PreparePitrRestore` on the first sidecar it can reach, with the Cassandra datacenter name and the timestamp. Medusa picks a base backup for every node, or rejects the restore.
3. The reconciler builds the host map from Medusa's answer and `GetBackups`, adds the `pitr` block, and stores the mapping in the job status. Every terminal failure happens up to this point.
4. The reconciler stops the datacenter. cass-operator drains every node. In each pod, the `preStop` hook of the `medusa` container returns only after Cassandra stopped and the spool is empty.
5. The reconciler sets `BACKUP_NAME=""`, `RESTORE_MAPPING` and `RESTORE_KEY` on the `medusa-restore` initContainer and starts the datacenter. Each initContainer restores the base SSTables and stages the segments of its node. Cassandra replays them up to the target during startup.
6. When the `CassandraDatacenter` is `Ready`, the reconciler refreshes the user secrets and sets `status.finishTime`.

## Decisions

### API and configuration

**Existing objects are extended. There is no new CRD and no new API version.** `spec.backup` on `MedusaRestoreJob` changed from required to optional. A CRD schema cannot say "exactly one of `backup` and `targetTimestamp`", so a validating webhook says it. The reconciler repeats the check for clusters that run without the webhook, and only before the restore starts: a failure later could leave the datacenter stopped. Relaxing `required` is a compatible schema change, and stored objects are not rewritten.

**The spec of a `MedusaRestoreJob` cannot change after the restore started** (#1873, found during implementation). The restore mapping is built once. A later spec change would leave the job restoring with a mapping from the old spec.

**`targetTimestamp` is a string from the job to Medusa.** It is RFC 3339 with a zone, or Unix epoch seconds as a decimal string. The operator validates it and never reformats it: the same string goes to the RPC and into `pitr.target_timestamp` of the mapping. Medusa parses it with one function for base selection and for the replay cutoff, so both use the same instant. History: the design first carried `target_timestamp_s` as whole seconds in an `int64`, because controller-gen refuses a float in a CRD schema. That was replaced on 2026-11-12. An operator-side formatter for Cassandra's `restore_point_in_time` format was built and removed the same day. A timestamp without a zone is rejected (#1880). The value must be in years 1970 to 9999, because Medusa's Python `datetime` cannot hold anything else.

**The operator exposes three `[pitr]` settings: `enabled`, the archive interval and the spool directory.** The staging directory and the restore grace period keep Medusa's defaults. The `[pitr]` block sits before `[logging]` in the `medusa.ini` template, because `CreateMedusaIni` appends keys after the template and they must stay under the last section, `[kubernetes]`.

**The `pitr` block travels in `RESTORE_MAPPING`.** The same JSON is set on every pod. The keys of `pitr.node_backups` are source node names, exactly as Medusa returned them. The operator never translates them. Each pod finds its source node through `host_map` and then its base backup in `node_backups`.

**A change to `spec.medusa.pitr` rolls the pods, through a hash annotation on the pod template.** Cassandra reads `commitlog_archiving.properties` once at start, and the sidecar starts its archiver thread at start. So a new setting needs a new pod. The annotation `k8ssandra.io/medusa-pitr-hash` exists only when `pitr` is set, so it never rolls a cluster that does not use PITR.

**PITR-enabled pods mount their own ConfigMap key** (#1910, found after implementation). The Medusa sidecar reloads when `medusa.ini` changes. With one key, `pitr.enabled: false` rewrote the file under the old pods. Their sidecars stopped the archiver while their `preStop` hooks still waited for an empty spool, and segments stayed behind. Now the `medusa.ini` key always holds the configuration without `[pitr]`. The `medusa-pitr.ini` key holds the enabled one, and PITR-enabled pods mount it at `/etc/medusa/medusa.ini`. When PITR is disabled or removed, the operator keeps the last `medusa-pitr.ini` in the ConfigMap, so terminating pods keep archiving until their spool is empty. The key stays after the roll. Enabling PITR again overwrites it.

### Restore path

**Every failure that a retry cannot fix happens before the datacenter stops.** `PreparePitrRestore` is read-only and checks every node of the datacenter in one call. One successful call on any reachable sidecar is the whole pre-flight. The reconciler builds the host map right after it. Only then is the restore marked prepared and the datacenter stopped. A terminal failure sets `status.finishTime` and `status.message`, and it never leaves a datacenter down.

**Errors are terminal or transient, and transient is the default.** `TerminalError` marks a failure that a retry cannot fix. controller-runtime retries everything else with backoff. Terminal are:

- gRPC `UNIMPLEMENTED`: the Medusa image has no PITR. This is the only image check. The image tag is a free string, and the operator has no table of which tag has which RPC.
- gRPC `InvalidArgument`, `FailedPrecondition` and `NotFound`: Medusa understood the request and refused it (#1886).
- Any response status other than `SUCCESS`. `IN_PROGRESS` is the zero value of the proto enum, so an unset status must not pass as accepted (#1886).
- A host map that does not fit the datacenter. It comes from the backups in storage and the datacenter topology, which a retry does not change.

Network errors, a failed `GetBackups` call and an exceeded deadline are transient. A 10 minute deadline bounds both calls: Medusa scans the bucket for them, and the reconcile context has no deadline, so a hung sidecar would block the worker forever (#1886). The RPC response carries no reason. The job message names the timestamp, and the log of the sidecar that served the call has the reason.

**A finished job is never reconciled again** (#1872, also for backup restores). Before, every operator restart walked each old restore job through the state machine again. That could roll the pods and start a datacenter that the user had stopped. The guard is on `status.finishTime` and runs before the `MedusaBackup` is fetched, so a job whose backup was purged also stops there. The user secrets are refreshed before `finishTime` is set, because nothing retries after it.

**The restore reconciler does not read the `K8ssandraCluster`.** The reconciler runs in the data plane, and the `K8ssandraCluster` exists only in the control plane. It does not need it. Whether a backup can be a PITR base is Medusa's check on the backups in storage. Whether the target archives now does not matter to the restore.

**The host map uses the same rack-by-rack pairing as a backup restore.** `PreparePitrRestore` returns `{source node: backup name}` with no rack or datacenter. `GetPitrHostMap` reads rack and datacenter for those nodes from `GetBackups`. The pairing code, shared with `GetHostMap`, sorts the racks by name and pairs node `j` of source rack `i` with pod `j` of target rack `i`. The restore is in place when every source name equals its target name. The operator builds no DNS name: it pairs on `BackupNode.host`, as the backup path does. The checks:

- The rack count is equal, and no source rack is larger than its target rack. The second case was a panic before, also for backup restores.
- The datacenter name is equal.
- Every target pod gets a source node.
- Every node in Medusa's answer belongs to the datacenter. Medusa gets the datacenter in the request, so a foreign node means that the answer cannot be trusted (#1886).
- Rack names are not compared (#1881). The design had the check in the shared code. It would have failed backup restores with different rack names that work today.

Rejected: call `GetHostMap` with one backup name from the answer. Each node can have a different base backup, so a node that is missing from the chosen backup gets no mapping. Deferred: rack and datacenter per node in the RPC response. It saves the `GetBackups` call; revisit if that call is too slow on large buckets.

**Medusa gets the Cassandra datacenter name, not the name of the `CassandraDatacenter` object.** They differ when `datacenterName` is set. Medusa stores the Cassandra name in its backups. The older Medusa calls of the operator get this wrong, see [Known limitations and open items](#known-limitations-and-open-items).

**`BACKUP_NAME` is cleared for a PITR restore.** There is no single backup. A value left by an earlier backup restore would open the backup gate of the restore entrypoint. To see that the patch reached the StatefulSets, the reconciler checks `BACKUP_NAME == ""` and `RESTORE_KEY`. The key is unique to the job and is written in the same update as the mapping, so it proves the mapping too. The design compared the marshalled mapping; that was dropped.

**The job finishes when the `CassandraDatacenter` is `Ready`, as a backup restore does. There is no replay probe and no timeout.** This is correct because replay runs inside Cassandra startup, and a node that cannot replay exits and never becomes ready (see [Contracts with Cassandra](#contracts-with-cassandra-the-management-api-and-cass-operator)). Any check beyond that would need the operator to read data or logs inside the pod, which the restore loop never does.

**A restore that does not finish gets a notice, not a timeout** (#1837). A failed replay keeps the job in progress with no signal on the job. So a PITR job whose datacenter is not ready 60 minutes after `status.datacenterStopped` gets a text in `status.message`. The job stays in progress and keeps requeuing, because large nodes can take longer while healthy. The clock starts at `datacenterStopped` and not at a new "started" field (2026-11-17): the patch and the start follow the stop within a minute. The 60 minutes are a constant. The text is cleared when the job finishes, because `message` is the `Error` column of `kubectl get medusarestorejob`. A backup restore never gets the notice.

### Final upload before a pod stops

**The problem.** A pod holds sealed segments in its spool that are not in the bucket yet, and a running node keeps writing more. If a pod dies with a full spool during an in-place restore, the restore initContainer lists the bucket and never sees those segments, so the replay ends before the target. The new sidecar then uploads them after the restore, into a timeline that was discarded.

**A `preStop` hook on the `medusa` container does the final upload. The reconciler does nothing for it.** The hook is in the pod template whenever `pitr.enabled` is true. So it covers every pod stop: a restore, a rolling restart, a node drain, a manual delete. It replaced an operator-side drain gate (alternative F).

**The hook waits for Cassandra first, and then for an empty spool.** Both containers get their `preStop` hooks at the same time. The hook of the `cassandra` container is cass-operator's drain call. Drain seals the active segment and waits for `archive_command`, so the last segment reaches the spool during the drain. A hook that only checked the spool could see it empty before that segment arrives. So the hook first waits until a TCP connect to the management API port on `127.0.0.1` is refused. The management API is the main process of the `cassandra` container, and the kubelet stops it only after the drain hook returned. In a trace run the port closed about 25 seconds before the container exited (#1898), so "port closed" means "drained", not "exited". The details:

- A plain TCP connect, not an HTTP call, so the hook does not depend on the TLS mode of the management API.
- Only a refused connection counts as "gone". Every other error counts as "still up", because waiting too long is the safe failure.
- Only regular files count in the spool, as in Medusa's archiver, so a stray directory cannot hold the hook. A missing spool directory counts as empty.
- The Medusa process runs during the hook, and its archiver keeps uploading.

**No barrier between pods is needed. The pod identity orders the upload before the replay.** A StatefulSet creates the new pod N only after the old pod N is gone, which is after its hook returned. Each pod replays only the segments of its own node. `status.datacenterStopped` is not that barrier: cass-operator reports the datacenter as stopped when it scales the StatefulSets to zero, while pods can still be in their hooks.

**The termination grace period is at least `120 + 2 × interval` seconds.** 120 is cass-operator's default and covers the drain and the exit of Cassandra. The hook then waits up to one archive interval for the next archiver tick, and the upload gets about one more interval. `interval` is `archiveIntervalSeconds`, or 60. A larger value that is already on the pod template is kept, so the operator never lowers a value the user chose (#1894). There is no field for it. It is set only when `pitr.enabled` is true.

**The hook uses only what the pod already has.** It needs `python3` from the Medusa image, a localhost port and a directory that the container mounts. Medusa stays unaware of Kubernetes: it never calls the API server, and it needed no new RPC or flag. The operator mirrors Medusa's default spool directory in one constant, `DefaultPitrSpoolDir`.

**Accepted costs and failures:**

- Every pod stop takes longer. A rolling restart of N pods adds up to N times one interval plus upload time.
- If only the `medusa` container restarts while Cassandra runs, the hook waits for the whole grace period. There is no data impact.
- If the hook does not finish inside the grace period (storage unreachable, archiver dead, slow upload), the kubelet kills the container and the pod gets a `FailedPreStopHook` warning event. For a plain restart this is only a delay: the new sidecar uploads the segments. For an in-place PITR restore the segments are missing from the replay. The operator cannot see it. The same happens when the sidecar is not running at the stop.

### Observability

**The operator holds no archiving status** (team decision, 2026-10-27). It never calls `GetCommitLogArchiveStatus`. The RPC stays in `medusa.proto` only so that the file matches Medusa's. Eight carriers for the status were tried before the cut (alternative E).

**Medusa's metrics go to the user's pipeline through Vector. The operator reads none of them** (#1859). The shipped form differs from the design, which had a fixed port 9100, a gate on `pitr.enabled` and no user field:

- The endpoint is on for every cluster with Medusa. Medusa's endpoint is opt-in and has no default port, so the operator renders `[monitoring] prometheus_port` and adds a `metrics` container port. There is no gate on PITR or on the Medusa version. A user source named `medusa_metrics_raw` replaces the scrape.
- The port is `serviceProperties.metricsPort`, default 9500. The usual ports are taken: 9100 by node_exporter, 9000 by the management API, 9103 by MCAC. The webhook rejects a port equal to the gRPC port. A check against the ports of the other containers was dropped in review: those ports belong to cass-operator, and the operator does not know them all.
- `serviceProperties.metricsTLS` reuses the gRPC certificates: Medusa serves the server secret, Vector presents the client secret. Vector checks the chain but not the hostname, as the operator's gRPC client does. One function, `MetricsTLSEnabled`, decides for `medusa.ini`, the Vector source and the certificate volume, so they never disagree, also for an object that skipped the webhook.
- Vector scrapes `127.0.0.1`, not `localhost`: Medusa listens on IPv4 only, and `localhost` can resolve to `::1`.
- A `medusa_metrics` transform tags the metrics (`container="medusa"`, pod, cluster, datacenter, rack) and feeds the existing `cassandra_metrics` transform. A sink that reads `cassandra_metrics` gets them with no change. With no such sink, the components are dropped like the other unused defaults.
- The operator ships no alert rules, no dashboards and no ServiceMonitor endpoint for these metrics.

### Changes for clusters that do not use PITR

The goal was no change at all. These changes reach every cluster:

- A finished `MedusaRestoreJob` is never reconciled again (#1872).
- A `MedusaRestoreJob` is validated at admission, and its spec cannot change after the restore started (#1838, #1873).
- A source rack larger than its target rack is an error, not a panic.
- Medusa's metrics endpoint is on (#1859). This changes `medusa.ini` and the pod template of every cluster with Medusa.

### Upgrade

**The data plane is upgraded first.** The restore runs in the data plane. An old data plane CRD prunes `targetTimestamp`, and the job then never stops the datacenter. The control plane only writes the Medusa configuration and the pod template, which an old data plane accepts. Before a downgrade, every PITR job must be finished and `pitr` must be off, because an old CRD drops both fields. The user guide and the release notes have the procedure.

## Contracts

### Contracts with Medusa

The operator depends on these Medusa behaviours. The status is for Medusa v0.32.0.

1. **`PreparePitrRestore` is read-only, picks only PITR-capable backups, and fails whole.** Held. A backup is PITR-capable only if it recorded a `snapshot_time`, which happens only with `pitr.enabled` at backup time. There is no fallback to another timestamp. If any node has no such backup before the target, the call fails. This is why the operator can fail before the datacenter stops.
2. **`PreparePitrRestore` takes its nodes from storage and limits them to the datacenter in the request.** Held. The node set is the newest complete cluster backup. So any sidecar can serve the call, also the sidecar of an out-of-place target.
3. **The spool is the whole upload queue.** Held. A sealed segment waits only in the spool, and its hardlink is removed only after storage has the segment. The `preStop` hook reads an empty spool as "everything is in the bucket".
4. **The restore initContainer runs a PITR restore from the `pitr` block of `RESTORE_MAPPING`, with no `BACKUP_NAME`.** Held, and the in-place and out-of-place e2e tests exercise it. The SSTable restore runs with an empty `BACKUP_NAME`. The replay is armed in the same initContainer run as the SSTable restore, also when the target has no `pitr` configuration. Each pod finds its source node through `host_map`.
5. **Replay stays armed until Cassandra completed one startup after the restore.** Not held. `.last-restore` records that Medusa prepared the restore, not that Cassandra finished the replay. Every replay failure ends in a pod recreation (contract 7 with cass-operator). The initContainer then sees a completed restore and writes properties without a cutoff. Cassandra replays the segments that are already in its commitlog directory with no cutoff. The node becomes ready with data past the target, and the job finishes. The completion rule needs this contract.
6. **Downloaded segments are verified against storage.** Not held. Cassandra accepts a truncated last segment (contract 4 with Cassandra).
7. **The staged segment set is complete.** There is no gap check at restore time, and a reliable one is not possible: segment ids are consecutive only inside one Cassandra run. Completeness rests on the archiving rules: Cassandra keeps a segment until `archive_command` succeeded, the spool is drained with retries, and purge keeps what the oldest kept backup needs.
8. **Every restore wipes the hints directory.** Held. Found after implementation in a trace run (#1897, thelastpickle/cassandra-medusa#1073): hints that survived the restore were delivered after startup and put back rows written after the target.
9. **The `medusa` container exits on `SIGTERM`.** Held. Found in the same trace run (#1898, thelastpickle/cassandra-medusa#1075): without it every pod stayed `Terminating` for the whole grace period after its hook returned.
10. **The metrics endpoint is served when `[monitoring] prometheus_port` is set, and a port that cannot be bound stops the sidecar.** Held. This is why the operator always sets the port, and why a port clash is a failed sidecar and not a missing metric.

### Contracts with Cassandra, the management API and cass-operator

The completion rule and the hook rest on these behaviours. They were checked in the code of Cassandra 4.1, management-api `master` and cass-operator v1.32.0. The replay failure path (item 7) was checked again on cass-operator v1.33.1 on 2026-11-26. Check them again when these versions move.

1. **Replay runs inside startup, before the node serves CQL.** `CassandraDaemon.setup()` calls `CommitLog.recoverSegmentsOnDisk()`, which first brings in the staged files (`CommitLogArchiver.maybeRestoreArchive()`) and then replays every file in the commitlog directory up to `restore_point_in_time`. The native transport starts after `setup()`.
2. **A replay error is fatal.** `CommitLogReplayException` ends in `exitOrFail(3)`. Two user settings turn the error into a log line: the JVM property `-Dcassandra.commitlog.ignorereplayerrors=true`, and `commit_failure_policy: ignore` in `cassandra.yaml`.
3. **A broken restore configuration is fatal too**: a `restore_point_in_time` that does not parse, or a `restore_directories` entry that cannot be listed. An absent properties file is not an error.
4. **Cassandra tolerates errors in the tail of the last segment** (`tolerateTruncation` for the last file only). A truncated download of the last staged segment replays in part, and the node becomes ready.
5. **Cassandra does not notice a missing segment.** It replays the files that are present.
6. **Readiness means that CQL works.** The management API readiness probe runs a query over the Unix socket, and that socket starts only after `setup()` returned. A pod cannot be `Ready` before the replay finished.
7. **cass-operator waits for a starting pod without a timeout, nothing starts Cassandra again in place, and a pod whose Cassandra exited is recreated.** The datacenter is `Ready` only after every pod is. cass-operator sets `MGMT_API_NO_KEEP_ALIVE=true`, so the management API does not start an exited Cassandra again. With management-api v0.1.129 or later, the liveness probe then fails and the kubelet restarts the container after about 45 seconds. cass-operator then deletes the pod as stuck (`DeletingStuckPod` event). With an older management-api the pod loses readiness and cass-operator deletes it after 10 minutes. Either way the StatefulSet creates the pod again on the same volume, and the initContainer runs again. So a replay failure is a cycle of pod recreations, not a crash loop in one pod.
8. **Replayed segments are deleted only after a complete replay.** A crash during replay leaves them in the commitlog directory. A second replay of the same set with the same cutoff is safe: the memtables were lost with the crash, so nothing is applied twice.
9. **cass-operator drains before it stops, and the pod drains again before it dies.** `CheckRackStoppedState` drains every node and then scales the StatefulSets to zero. The `cassandra` container also has a `preStop` drain hook, and the default grace period is 120 seconds. Drain seals the active segment and blocks on `archive_command`. A second drain on a drained node returns at once.
10. **cass-operator reports the datacenter as stopped at scale to zero.** It does not wait for terminating pods.
11. **Segment ids increase across Cassandra runs.** A run starts its ids at the larger of its start time in milliseconds and the highest id on disk plus one. The e2e tests use this to tell an upload of the old timeline from one of the new timeline.

## Alternatives considered

**A. A new `MedusaPitrRestoreJob` CRD.** Rejected. It needs new RBAC and a new controller, and it repeats the whole stop, patch and start logic of `MedusaRestoreJob`. The existing flow needed one branch.

**B. The `pitr` block in a separate ConfigMap or annotation.** Rejected. It is a second channel next to `RESTORE_MAPPING`, with a new object to manage and clean up.

**C. `GetHostMap` unchanged on the PITR path**, and **D. rack and datacenter from `PreparePitrRestore`.** See the host map decision.

**E. Archiving status in the operator.** The whole surface was cut. The carriers that were tried, in order:

1. The control plane polls pod IPs over gRPC. Pod IPs of a remote data plane are not routable from the control plane.
2. Medusa writes pod annotations. Medusa must stay unaware of Kubernetes.
3. The data plane operator writes a ConfigMap. A ConfigMap holds configuration, not status.
4. The data plane operator writes `CassandraDatacenter` annotations. The control plane applies the `CassandraDatacenter` with a full copy and wipes them.
5. The data plane operator writes pod annotations. It needs `patch` on pods, pod informers in every remote cache, and writes to pods that the operator does not own.
6. A new CRD. Too much surface for one status map.
7. A roll-up into `K8ssandraCluster.status` from a second control plane controller. Its patch conflicts with the status update of the `K8ssandraCluster` reconciler. A patch into a missing `status.datacenters` key also creates a phantom datacenter that the decommission path acts on.
8. A `MedusaBackupSchedule` with a new operation type, read on its tick and written to its own status. Accepted on 2026-10-26 as the least unsound, then cut the next day with the rest.

If health reporting comes back, start from this list. Four rules shaped it: Medusa never calls the API server; a ConfigMap does not carry status; no new CRD for one status map; no periodic status write can trigger full `K8ssandraCluster` reconciles.

**F. An operator-side drain gate before an in-place PITR restore.** The reconciler read `GetCommitLogArchiveStatus` on every pod, drained every node through the management API and polled the pending count until it was zero, with a timeout. Superseded on 2026-10-27. It needed the status RPC, a new management API call, a status field and a timeout that left nodes drained on failure. It also ran only for in-place PITR restores, so a plain rolling restart could still leave segments behind. The hook checks the spool itself, on every pod stop, with no operator code in the loop.

## Known limitations and open items

The user guide lists the limitations from the user's side. This list adds the design reasons.

- **Repeated PITR restores of one datacenter replay a discarded timeline.** Cassandra has no timelines, and segments are found by upload time only. A second restore to a time after the first one brings back the writes that the first one rolled back ([figure](pitrAfterPitr.png)). A timeline floor is a separate effort. The final upload before a pod stops does not replace it.
- **A pod recreated during replay can finish the job with data past the target** (Medusa contract 5). The e2e test with a corrupt segment does not show it: a corrupt segment fails with or without that contract.
- **`restore_point_in_time` stays in the properties file after a restore** (thelastpickle/cassandra-medusa#1080). A second Cassandra start in the same pod would replay the live commitlog with the old cutoff and drop newer writes. Under cass-operator nothing starts Cassandra twice in one pod (Cassandra contract 7), so only a manual `/lifecycle/start` reaches it. One marker, written after Cassandra completed a startup, would fix this item and the one above.
- **Downloads are not verified and gaps are not detected** (Medusa contracts 6 and 7). The job can finish with a data gap.
- **A hook that runs out of grace period leaves a gap in an in-place restore**, and only a pod event shows it.
- **The stuck-restore notice has gaps.** It names no pod and no error, because the operator does not read Cassandra logs. While cass-operator keeps the datacenter `Updating`, the reconciler still waits for the update, not for readiness, and the message stays empty past 60 minutes.
- **The two Cassandra settings that hide replay errors are not checked** (Cassandra contract 2). The user guide lists them as unsupported.
- **Two unfinished restore jobs for one datacenter send conflicting stop and start requests.** There is no guard.
- **Archived segments are purged only while PITR is enabled** (thelastpickle/cassandra-medusa#1061).
- **The `datacenterName` override breaks the older Medusa calls.** The purge schedule sets `cassandraDatacenter` to the Cassandra name, and the task controller uses that value as the object name. The `prepare_restore` task passes the object name where Medusa expects the Cassandra name. Found in the design review; not fixed. The PITR call is not affected.
- **Not built, to add only on request:** a field for the termination grace period (if hook timeouts are reported), an opt-out for the metrics endpoint, a ServiceMonitor endpoint for Medusa's metrics.
