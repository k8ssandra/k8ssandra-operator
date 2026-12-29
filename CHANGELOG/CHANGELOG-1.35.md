# Changelog

Changelog for the K8ssandra Operator, new PRs should update the `unreleased` section below with entries describing the changes like:

```markdown
* [CHANGE]
* [FEATURE]
* [ENHANCEMENT]
* [BUGFIX]
* [DOCS]
* [TESTING]
```

When cutting a new release, update the `unreleased` heading to the tag being generated and date, like `## vX.Y.Z - YYYY-MM-DD` and create a new placeholder section for `unreleased` entries.

## unreleased

## v1.35.0 - 2026-12-07

* [CHANGE] Update cass-operator to v1.33.2 (Helm chart 0.68.2) and k8ssandra-client to v0.9.5
* [CHANGE] [#1911](https://github.com/k8ssandra/k8ssandra-operator/issues/1911) Bump cassandra-medusa to 0.32.0
* [FEATURE] [#1832](https://github.com/k8ssandra/k8ssandra-operator/issues/1832) Add PITR APIs and CRDs
* [FEATURE] [#1833](https://github.com/k8ssandra/k8ssandra-operator/issues/1833) Pass PITR config to Medusa, update pod's annotation on a PITR config change so we force a restart
* [FEATURE] [#1838](https://github.com/k8ssandra/k8ssandra-operator/issues/1838) Add a validating webhook for MedusaRestoreJob that requires exactly one of spec.backup and spec.targetTimestamp
* [FEATURE] [#1835](https://github.com/k8ssandra/k8ssandra-operator/issues/1835) Add the PITR branch to the MedusaRestoreJob reconciler
* [FEATURE] [#1836](https://github.com/k8ssandra/k8ssandra-operator/issues/1836) Add a preStop hook to the medusa container and raise the termination grace period when PITR is enabled, so the commit log spool is uploaded before the pod stops
* [FEATURE] [#1837](https://github.com/k8ssandra/k8ssandra-operator/issues/1837) Set a stuck-replay notice in the status message of a PITR MedusaRestoreJob whose DC is not back in 60 minutes
* [FEATURE] [#1843](https://github.com/k8ssandra/k8ssandra-operator/issues/1843) Document Medusa point-in-time recovery, including archiving, in-place and out-of-place restores, and recovery from failures
* [FEATURE] [#1859](https://github.com/k8ssandra/k8ssandra-operator/issues/1859) Enable Medusa's Prometheus metrics endpoint and scrape it with the Vector agent, tagged with `container="medusa"`. New `serviceProperties.metricsPort` and `serviceProperties.metricsTLS` (mutual TLS with the gRPC certificates)
* [ENHANCEMENT] [#1831](https://github.com/k8ssandra/k8ssandra-operator/issues/1831) Add PITR RPCs to the Medusa client
* [ENHANCEMENT] [#1834](https://github.com/k8ssandra/k8ssandra-operator/issues/1834) Add `TerminalError`, split `GetHostMap` and add `GetPitrHostMap` for PITR restores.
* [ENHANCEMENT] [#1883](https://github.com/k8ssandra/k8ssandra-operator/issues/1883) Run Medusa purge and prepare_restore tasks on all Cassandra pods in parallel. Set the `medusa.k8ssandra.io/task-concurrency` annotation to `rack` or `pod` to run on one rack or one pod at a time
* [ENHANCEMENT] [#1848](https://github.com/k8ssandra/k8ssandra-operator/issues/1848) Look up a backup summary with the `GetBackup` gRPC call instead of listing every backup, which greatly reduces the memory the Medusa sidecar needs to answer
* [BUGFIX] [#1872](https://github.com/k8ssandra/k8ssandra-operator/issues/1872) Don't re-run finished MedusaRestoreJobs, which restarted or started the datacenter on every operator restart. User secrets are now refreshed before the restore is marked finished
* [BUGFIX] [#1873](https://github.com/k8ssandra/k8ssandra-operator/issues/1873) Reject MedusaRestoreJob spec changes once the restore has started
* [BUGFIX] [#1873](https://github.com/k8ssandra/k8ssandra-operator/issues/1873) Requeue rebuild polling after the default delay instead of 15ns
* [BUGFIX] [#1873](https://github.com/k8ssandra/k8ssandra-operator/issues/1873) Reconcile Reaper and telemetry for the correct DC when datacenters are reordered by upgrade priority
* [BUGFIX] [#1873](https://github.com/k8ssandra/k8ssandra-operator/issues/1873) Keep K8ssandraCluster status updates made earlier in a reconcile when the operator writes annotations or finalizers mid-pass
* [BUGFIX] [#1873](https://github.com/k8ssandra/k8ssandra-operator/issues/1873) Skip K8ssandraCluster webhook validation for metadata-only updates and objects being deleted
* [BUGFIX] [#1873](https://github.com/k8ssandra/k8ssandra-operator/issues/1873) Do not create a second refresh K8ssandraTask when the spec changes during a refresh
* [BUGFIX] [#1873](https://github.com/k8ssandra/k8ssandra-operator/issues/1873) Surface contact-points service reconcile errors and mirror one Endpoint per address
* [BUGFIX] [#1873](https://github.com/k8ssandra/k8ssandra-operator/issues/1873) Report an error when the per-node ConfigMap is not owned by the operator
* [BUGFIX] [#1873](https://github.com/k8ssandra/k8ssandra-operator/issues/1873) Clean up DCs that are still being decommissioned when a K8ssandraCluster is deleted
* [BUGFIX] [#1873](https://github.com/k8ssandra/k8ssandra-operator/issues/1873) Preserve finalizers and annotations set by others when updating a CassandraDatacenter
* [BUGFIX] [#1873](https://github.com/k8ssandra/k8ssandra-operator/issues/1873) Apply a stop requested during a DC rebuild once the rebuild finishes
* [BUGFIX] [#1873](https://github.com/k8ssandra/k8ssandra-operator/issues/1873) Never pick the rebuild target DC as its own source when it uses a datacenterName override
* [BUGFIX] [#1873](https://github.com/k8ssandra/k8ssandra-operator/issues/1873) Allow deleting a K8ssandraTask whose datacenter was removed from the cluster, and run explicit DC lists in listed order
* [BUGFIX] [#1887](https://github.com/k8ssandra/k8ssandra-operator/issues/1887) Don't fail a MedusaBackupJob pod while Medusa hasn't written its backup to the storage yet. A pod whose backup isn't found stays in progress for 5 minutes after the job started
* [BUGFIX] [#967](https://github.com/k8ssandra/k8ssandra-operator/issues/967) Fix Medusa gRPC client address formatting for IPv6 pod IPs
* [BUGFIX] [#1848](https://github.com/k8ssandra/k8ssandra-operator/issues/1848) Create the MedusaBackup before marking the MedusaBackupJob as finished, so that a transient failure no longer loses it permanently. Also, report a failure instead of ignoring it.
* [BUGFIX] [#1910](https://github.com/k8ssandra/k8ssandra-operator/issues/1910) Keep Medusa archiving on terminating pods when PITR is disabled or removed, giving them time to upload queued commitlog segments within the existing termination grace period.
* [DOCS] []() Add PITR orchestration design doc
* [TESTING] [#1870](https://github.com/k8ssandra/k8ssandra-operator/issues/1870) Raise the host inotify limits before creating kind clusters in CI, as Ubuntu 26.04 runners don't apply them at boot

