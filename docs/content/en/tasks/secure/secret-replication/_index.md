---
title: "Secure Secret replication"
linkTitle: "Secret replication"
description: "Authorize ReplicatedSecret routes and migrate existing destinations safely."
weight: 20
---

ReplicatedSecret is a privileged API: its controller reads matching Secrets, updates their hash annotations, and writes copies to local or remote namespaces. K8ssandra Operator therefore denies replication unless the resource, caller, and destination route are all explicitly authorized.

## Admission requirements

A ReplicatedSecret must have:

* A non-empty label selector. A missing selector and `selector: {}` are rejected.
* At least one destination.
* No duplicate destinations after an omitted target namespace is resolved to the ReplicatedSecret namespace.
* No local destination that resolves to the unchanged source Secret.

For local-cluster access, the admission caller needs:

* `list` and `update` on Secrets in the ReplicatedSecret namespace.
* `get`, `list`, `create`, `update`, and `delete` on Secrets in each local target namespace.

The webhook checks these permissions with Kubernetes SubjectAccessReview. A missing identity, denial, or review error rejects the request. The operator ServiceAccount needs cluster-scoped permission to create `subjectaccessreviews`; the Helm and Kustomize installations include a dedicated ClusterRole and ClusterRoleBinding when cluster-scoped resources are enabled.

Create, update, and delete requests are authorized. Delete admission evaluates the stored ReplicatedSecret spec before allowing the controller to clean up destination Secrets. Only the configured operator ServiceAccount can bypass these checks for an update that exclusively removes finalizers during deletion.

Admission records a digest of the authorized spec in the `replication.k8ssandra.io/authorized-spec-hash` annotation. The controller performs no Secret access when that annotation is missing or does not match the current spec.

The Helm chart enables Secret replication only for a control-plane installation that can install cluster-scoped admission and SubjectAccessReview resources. Restricted and data-plane installations leave the SecretSync controller disabled.

## Authorize remote namespace routes

Remote Secret replication is denied unless the referenced ClientConfig contains an exact namespace mapping:

```yaml
apiVersion: config.k8ssandra.io/v1beta1
kind: ClientConfig
metadata:
  name: data-plane
  namespace: k8ssandra-operator
spec:
  contextName: data-plane
  kubeConfigSecret:
    name: data-plane-kubeconfig
  secretReplication:
    namespaceMappings:
      - sourceNamespace: team-a
        targetNamespace: team-a
      - sourceNamespace: team-a
        targetNamespace: team-a-medusa
```

Mappings are exact and do not support wildcards. An omitted `secretReplication` field or empty `namespaceMappings` list denies every route. Restart the control-plane operator after changing a ClientConfig because remote clients and their policies are loaded at startup.

The ClientConfig policy does not replace RBAC in the remote cluster. The identity in the referenced kubeconfig must also have the required Secret permissions in each target namespace.

## Destination ownership

The controller marks each new copy with:

* `k8ssandra.io/replicated-secret-name=<namespace>.<name>`
* `replication.k8ssandra.io/owner-uid=<ReplicatedSecret UID>`

Both values must match before the controller updates or deletes a destination. Recreating a ReplicatedSecret with the same name produces a new UID and does not adopt copies from the previous object. Source-controlled ownership metadata is ignored.

## Upgrade existing installations

1. Upgrade the CRDs, webhook configurations, dedicated SubjectAccessReview RBAC, and operator together.
2. Add exact `secretReplication.namespaceMappings` entries to every ClientConfig used by a ReplicatedSecret, then restart the operator.
3. Reapply each standalone ReplicatedSecret so mutating and validating admission can authorize its current spec. Operator-generated ReplicatedSecrets are restamped during K8ssandraCluster reconciliation.
4. Inspect pre-existing destination Secrets. Copies without the UID annotation are intentionally not adopted or overwritten. Back them up, then either remove them so the controller can create new owned copies, or change the target namespace/prefix. Do not forge the ownership annotation.
5. Verify the new destination label and UID annotation before removing any backup.

During migration, an unstamped or unauthorized ReplicatedSecret remains inert. Its delete request must still pass admission authorization; after deletion starts, the controller removes its finalizer without accessing destination Secrets.
