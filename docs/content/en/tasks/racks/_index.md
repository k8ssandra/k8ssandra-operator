---
title: "Spread nodes across racks using affinities"
linkTitle: "Rack affinities"
description: "How to spread nodes across racks using affinities"
---

This topic explains how to configure K8ssandra to spread nodes across racks using affinities.

## Prerequisites

1. Kubernetes cluster with the K8ssandra operators deployed:
    * If you haven't already installed a `K8ssandraCluster` using K8ssandra Operator, see the [local install]({{< relref "/install/local" >}}) topic.

## Create a cluster with multiple racks

In order to spread nodes across racks, we need to create a `K8ssandraCluster` object with multiple racks defined. For example:


```yaml
apiVersion: k8ssandra.io/v1alpha1
kind: K8ssandraCluster
metadata:
   name: my-k8ssandra
spec:
   cassandra:
      serverVersion: "4.0.5"
      datacenters:
         - metadata:
              name: dc1
           size: 3
           racks:
            - name: r1
            - name: r2
            - name: r3
      storageConfig:
         cassandraDataVolumeClaimSpec:
            storageClassName: standard
            accessModes:
               - ReadWriteOnce
            resources:
               requests:
                  storage: 5Gi

```

The above definition will result in the creation of a `CassandraDatacenter` object named `dc1` with 3 racks and one node per rack.  
Since we're not defining rack affinities, the racks will be placed on arbitrary worker nodes.  
In order to provide some availability guarantees, we need to define rack affinities so that each rack will be tied to a specific zone.  
k8ssandra-operator uses Kubernetes [node affinities](https://kubernetes.io/docs/concepts/scheduling-eviction/assign-pod-node/#node-affinity) of type `requiredDuringSchedulingIgnoredDuringExecution` to achieve this, in order to avoid scheduling nodes in the wrong zone.  
  
Let's take the example of a Google Kubernetes Engine (GKE) cluster running in GCP, and spreading over 3 zones: `us-central1-a`, `us-central1-b` and `us-central1-c`.
Each worker node will get a `topology.kubernetes.io/zone` label with the corresponding zone name.  
Now let's map our racks over the zones:

```yaml
apiVersion: k8ssandra.io/v1alpha1
kind: K8ssandraCluster
metadata:
   name: my-k8ssandra
spec:
   cassandra:
      serverVersion: "4.0.5"
      datacenters:
         - metadata:
              name: dc1
           size: 3
           racks:
            - name: r1
               nodeAffinityLabels:
                  "topology.kubernetes.io/zone": us-central1-a
            - name: r2
               nodeAffinityLabels:
                  "topology.kubernetes.io/zone": us-central1-b
            - name: r3
               nodeAffinityLabels:
                  "topology.kubernetes.io/zone": us-central1-c
      storageConfig:
         cassandraDataVolumeClaimSpec:
            storageClassName: standard
            accessModes:
               - ReadWriteOnce
            resources:
               requests:
                  storage: 5Gi
```

The `nodeAffinityLabels` field is a map of key/value pairs that will be used to create the node affinity. As such, it can take multiple entries if the affinity is required to match multiple labels.

## Rolling out changes to several nodes of a rack in parallel

By default, a change that modifies the Cassandra pods (resources, JVM options, `cassandra.yaml` settings, version upgrades...) is rolled out one pod at a time. Set `maxUnavailable` to update several pods of the same rack simultaneously:

```yaml
apiVersion: k8ssandra.io/v1alpha1
kind: K8ssandraCluster
metadata:
  name: my-k8ssandra
spec:
  cassandra:
    serverVersion: "4.0.17"
    maxUnavailable: 1            # default for all the datacenters
    datacenters:
      - metadata:
          name: dc1
        size: 9
        maxUnavailable: "100%"   # overrides the default: update a whole rack at a time
        racks:
          - name: r1
          - name: r2
          - name: r3
    storageConfig:
      cassandraDataVolumeClaimSpec:
        storageClassName: standard
        accessModes:
          - ReadWriteOnce
        resources:
          requests:
            storage: 5Gi
```

The value is either a number of pods or a percentage of the pods of a single rack. Racks are always updated one after the other, regardless of this setting.

This requires Kubernetes 1.35 or higher with the `MaxUnavailableStatefulSet` [feature gate](https://kubernetes.io/docs/reference/command-line-tools-reference/feature-gates/) enabled. The gate is enabled by default in 1.35.0 to 1.35.3 and from 1.37 onwards, but disabled by default in 1.35.4 and later 1.35 patch releases, and in 1.36. When the gate is disabled, Kubernetes ignores the setting and pods are still updated one at a time. Leave `maxUnavailable` unset in that case: it would not speed up rollouts, but it would still lower `minAvailable` in the `PodDisruptionBudget` of the datacenter.

Before raising `maxUnavailable`, make sure that your keyspaces can tolerate the loss of that many nodes in a rack. With `NetworkTopologyStrategy`, a replication factor of 3 and at least 3 racks, each rack holds at most one replica of any given token range, so `LOCAL_QUORUM` requests still succeed while a whole rack is being updated. In a datacenter with a single rack, or with fewer racks than the replication factor, updating several nodes at once can make data unavailable.

## Scaling a multi-rack datacenter

See the [Scaling a multi-rack datacenter]({{< relref "/tasks/scale/#scaling-a-multi-rack-datacenter" >}}) topic for information about this operation.

## Next steps

* Explore other K8ssandra Operator [tasks]({{< relref "/tasks" >}}).
* See the [Reference]({{< relref "/reference" >}}) topics for information about K8ssandra Operator
  Custom Resource Definitions (CRDs) and the single K8ssandra Operator Helm chart.
