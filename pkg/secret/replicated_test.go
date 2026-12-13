package secret

import (
	"context"
	"testing"

	"github.com/go-logr/logr"
	k8ssandraapi "github.com/k8ssandra/k8ssandra-operator/apis/k8ssandra/v1alpha1"
	replicationapi "github.com/k8ssandra/k8ssandra-operator/apis/replication/v1alpha1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
)

func TestLabelIsSet(t *testing.T) {
	kcKey := client.ObjectKey{Namespace: "namespace", Name: "name"}
	targets := []replicationapi.ReplicationTarget{{Namespace: "default", K8sContextName: "cluster-1"}}
	repSec := generateReplicatedSecret(kcKey, targets)

	assert.Equal(t, repSec.Labels[k8ssandraapi.K8ssandraClusterNamespaceLabel], kcKey.Namespace)
	assert.Equal(t, repSec.Labels[k8ssandraapi.K8ssandraClusterNameLabel], kcKey.Name)
}

func TestRandomPasswordGen(t *testing.T) {
	username, err := generateRandomString(usernameCharacters, 8)
	require.NoError(t, err)
	password, err := generateRandomString(passwordCharacters, 24)
	require.NoError(t, err)

	assert.Equal(t, 8, len(username))
	assert.Equal(t, 24, len(password))
}

func TestDefaultSuperuserSecretName(t *testing.T) {
	clusterName := "dc1"
	clusterName2 := "d-c-1"

	superUsername := DefaultSuperuserSecretName(clusterName)
	superUsername2 := DefaultSuperuserSecretName(clusterName2)

	assert.Equal(t, "dc1-superuser", superUsername)
	assert.Equal(t, "d-c-1-superuser", superUsername2)
}

func TestRequiresUpdate(t *testing.T) {
	assert := assert.New(t)
	kcKey := client.ObjectKey{Namespace: "namespace", Name: "name"}
	targets := []replicationapi.ReplicationTarget{{Namespace: "default", K8sContextName: "cluster-1"}}
	desiredRepSec := generateReplicatedSecret(kcKey, targets)

	// Labels should allow additional stuff, but must have our desired ones
	currentRepSec := generateAuthorizedReplicatedSecret(t, kcKey, targets)
	assert.False(requiresUpdate(currentRepSec, desiredRepSec))

	currentRepSec.Labels["my-personal-one"] = "supersecret"
	assert.False(requiresUpdate(currentRepSec, desiredRepSec))

	currentRepSec.Labels[k8ssandraapi.K8ssandraClusterNameLabel] = "wrong-cluster"
	assert.True(requiresUpdate(currentRepSec, desiredRepSec))

	// ReplicationTargets can include additional stuff, but not remove our targets
	currentRepSec = generateAuthorizedReplicatedSecret(t, kcKey, targets)
	assert.False(requiresUpdate(currentRepSec, desiredRepSec))

	currentRepSec.Spec.ReplicationTargets = append(currentRepSec.Spec.ReplicationTargets, replicationapi.ReplicationTarget{
		K8sContextName: "some-distant-backup-galaxy",
	})
	require.NoError(t, replicationapi.SetReplicatedSecretSpecHash(currentRepSec))
	assert.False(requiresUpdate(currentRepSec, desiredRepSec))

	currentRepSec.Spec.ReplicationTargets = []replicationapi.ReplicationTarget{
		{
			K8sContextName: "some-distant-backup-galaxy",
		},
	}
	assert.True(requiresUpdate(currentRepSec, desiredRepSec))

	// Selector must always match what we have, nothing additional even allowed
	currentRepSec = generateAuthorizedReplicatedSecret(t, kcKey, targets)
	assert.False(requiresUpdate(currentRepSec, desiredRepSec))

	currentRepSec.Spec.Selector.MatchLabels["new-matcher"] = "my-only-work"
	assert.True(requiresUpdate(currentRepSec, desiredRepSec))

	currentRepSec = generateAuthorizedReplicatedSecret(t, kcKey, targets)
	assert.False(requiresUpdate(currentRepSec, desiredRepSec))

	currentRepSec.Spec.Selector.MatchLabels = make(map[string]string)
	assert.True(requiresUpdate(currentRepSec, desiredRepSec))
}

func TestRequiresUpdateNoContext(t *testing.T) {
	assert := assert.New(t)
	kcKey := client.ObjectKey{Namespace: "namespace", Name: "name"}
	targets := []replicationapi.ReplicationTarget{{Namespace: "default", K8sContextName: "cluster-1"}}
	desiredRepSec := generateReplicatedSecret(kcKey, targets)

	// Labels should allow additional stuff, but must have our desired ones
	currentRepSec := generateAuthorizedReplicatedSecret(t, kcKey, targets)
	assert.False(requiresUpdate(currentRepSec, desiredRepSec))

	targets = []replicationapi.ReplicationTarget{{Namespace: "default", K8sContextName: "cluster-1"}, {Namespace: "dc2"}}
	desiredRepSec = generateReplicatedSecret(kcKey, targets)
	assert.True(requiresUpdate(currentRepSec, desiredRepSec))
}

func TestRequiresUpdateWhenAuthorizationHashIsMissingOrStale(t *testing.T) {
	kcKey := client.ObjectKey{Namespace: "namespace", Name: "name"}
	targets := []replicationapi.ReplicationTarget{{Namespace: "default", K8sContextName: "cluster-1"}}
	desired := generateReplicatedSecret(kcKey, targets)
	current := generateReplicatedSecret(kcKey, targets)

	assert.True(t, requiresUpdate(current, desired))

	require.NoError(t, replicationapi.SetReplicatedSecretSpecHash(current))
	assert.False(t, requiresUpdate(current, desired))

	current.Annotations[replicationapi.ReplicatedSecretSpecHashAnnotation] = "stale"
	assert.True(t, requiresUpdate(current, desired))
}

func TestReconcileReplicatedSecretOmitsNoOpTargetsAndDeduplicatesRoutes(t *testing.T) {
	ctx := context.Background()
	scheme := replicatedSecretTestScheme()
	kc := &k8ssandraapi.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{Name: "cluster", Namespace: "source", UID: "cluster-uid"},
		Spec: k8ssandraapi.K8ssandraClusterSpec{
			Cassandra: &k8ssandraapi.CassandraClusterTemplate{
				Datacenters: []k8ssandraapi.CassandraDatacenterTemplate{
					{Meta: k8ssandraapi.EmbeddedObjectMeta{Name: "local"}},
					{Meta: k8ssandraapi.EmbeddedObjectMeta{Name: "same-namespace", Namespace: "source"}},
					{Meta: k8ssandraapi.EmbeddedObjectMeta{Name: "remote"}, K8sContext: "data-plane"},
					{
						Meta:       k8ssandraapi.EmbeddedObjectMeta{Name: "duplicate", Namespace: "source"},
						K8sContext: "data-plane",
					},
				},
			},
		},
	}
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()

	require.NoError(t, ReconcileReplicatedSecret(ctx, fakeClient, scheme, kc, logr.Discard()))

	replicatedSecret := &replicationapi.ReplicatedSecret{}
	require.NoError(t, fakeClient.Get(ctx, client.ObjectKey{Name: kc.Name, Namespace: kc.Namespace}, replicatedSecret))
	require.Len(t, replicatedSecret.Spec.ReplicationTargets, 1)
	assert.Equal(t, "data-plane", replicatedSecret.Spec.ReplicationTargets[0].K8sContextName)
}

func TestReconcileReplicatedSecretDoesNotCreateEmptyResourceAndDeletesOwnedObsoleteResource(t *testing.T) {
	ctx := context.Background()
	scheme := replicatedSecretTestScheme()
	kc := &k8ssandraapi.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{Name: "cluster", Namespace: "source", UID: "cluster-uid"},
		Spec: k8ssandraapi.K8ssandraClusterSpec{
			Cassandra: &k8ssandraapi.CassandraClusterTemplate{
				Datacenters: []k8ssandraapi.CassandraDatacenterTemplate{
					{Meta: k8ssandraapi.EmbeddedObjectMeta{Name: "local"}},
				},
			},
		},
	}

	t.Run("does not create", func(t *testing.T) {
		fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()
		require.NoError(t, ReconcileReplicatedSecret(ctx, fakeClient, scheme, kc, logr.Discard()))

		err := fakeClient.Get(ctx, client.ObjectKey{Name: kc.Name, Namespace: kc.Namespace}, &replicationapi.ReplicatedSecret{})
		assert.True(t, apierrors.IsNotFound(err))
	})

	t.Run("deletes owned obsolete resource", func(t *testing.T) {
		existing := generateAuthorizedReplicatedSecret(t, client.ObjectKey{Name: kc.Name, Namespace: kc.Namespace}, []replicationapi.ReplicationTarget{
			{K8sContextName: "removed-data-plane"},
		})
		require.NoError(t, controllerutil.SetControllerReference(kc, existing, scheme))
		fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(existing).Build()

		require.NoError(t, ReconcileReplicatedSecret(ctx, fakeClient, scheme, kc, logr.Discard()))

		err := fakeClient.Get(ctx, client.ObjectKey{Name: kc.Name, Namespace: kc.Namespace}, &replicationapi.ReplicatedSecret{})
		assert.True(t, apierrors.IsNotFound(err))
	})

	t.Run("preserves unowned resource", func(t *testing.T) {
		existing := generateAuthorizedReplicatedSecret(t, client.ObjectKey{Name: kc.Name, Namespace: kc.Namespace}, []replicationapi.ReplicationTarget{
			{K8sContextName: "user-managed-data-plane"},
		})
		fakeClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(existing).Build()

		require.NoError(t, ReconcileReplicatedSecret(ctx, fakeClient, scheme, kc, logr.Discard()))

		err := fakeClient.Get(ctx, client.ObjectKey{Name: kc.Name, Namespace: kc.Namespace}, &replicationapi.ReplicatedSecret{})
		require.NoError(t, err)
	})
}

func TestCreateOrUpdateReplicatedSecretHashOnlyUpdatePreservesUserExtensions(t *testing.T) {
	ctx := context.Background()
	scheme := replicatedSecretTestScheme()
	kc := &k8ssandraapi.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{Name: "cluster", Namespace: "source", UID: "cluster-uid"},
	}
	key := client.ObjectKey{Name: kc.Name, Namespace: kc.Namespace}
	managedTarget := replicationapi.ReplicationTarget{K8sContextName: "data-plane", Namespace: "target"}
	fakeClient := fake.NewClientBuilder().WithScheme(scheme).Build()

	require.NoError(t, createOrUpdateReplicatedSecret(
		ctx,
		generateReplicatedSecret(key, []replicationapi.ReplicationTarget{managedTarget}),
		kc,
		scheme,
		fakeClient,
		logr.Discard(),
	))

	current := &replicationapi.ReplicatedSecret{}
	require.NoError(t, fakeClient.Get(ctx, key, current))
	current.Labels["user-label"] = "preserved"
	current.Spec.ReplicationTargets = append(
		current.Spec.ReplicationTargets,
		replicationapi.ReplicationTarget{K8sContextName: "archive", Namespace: "archive"},
	)
	require.NoError(t, fakeClient.Update(ctx, current))

	require.NoError(t, createOrUpdateReplicatedSecret(
		ctx,
		generateReplicatedSecret(key, []replicationapi.ReplicationTarget{managedTarget}),
		kc,
		scheme,
		fakeClient,
		logr.Discard(),
	))

	updated := &replicationapi.ReplicatedSecret{}
	require.NoError(t, fakeClient.Get(ctx, key, updated))
	assert.Equal(t, "preserved", updated.Labels["user-label"])
	assert.Len(t, updated.Spec.ReplicationTargets, 2)
	assert.False(t, replicationapi.HasValidReplicatedSecretSpecHash(updated), "fake client proves production did not self-stamp")
}

func generateAuthorizedReplicatedSecret(
	t *testing.T,
	kcKey client.ObjectKey,
	targets []replicationapi.ReplicationTarget,
) *replicationapi.ReplicatedSecret {
	t.Helper()
	replicatedSecret := generateReplicatedSecret(kcKey, targets)
	require.NoError(t, replicationapi.SetReplicatedSecretSpecHash(replicatedSecret))
	return replicatedSecret
}

func replicatedSecretTestScheme() *runtime.Scheme {
	scheme := runtime.NewScheme()
	utilruntime.Must(k8ssandraapi.AddToScheme(scheme))
	utilruntime.Must(replicationapi.AddToScheme(scheme))
	return scheme
}

// controllers/secret_controller_test.go tests VerifyReplicatedSecret
