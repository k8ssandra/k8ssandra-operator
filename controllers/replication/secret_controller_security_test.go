package replication

import (
	"context"
	"testing"

	"github.com/go-logr/logr"
	coreapi "github.com/k8ssandra/k8ssandra-operator/apis/k8ssandra/v1alpha1"
	api "github.com/k8ssandra/k8ssandra-operator/apis/replication/v1alpha1"
	"github.com/k8ssandra/k8ssandra-operator/pkg/clientcache"
	"github.com/k8ssandra/k8ssandra-operator/pkg/config"
	"github.com/k8ssandra/k8ssandra-operator/pkg/utils"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestSyncSecretsToTargetCreatesUIDBoundSecretAndFiltersReservedMetadata(t *testing.T) {
	ctx := context.Background()
	scheme := replicationTestScheme(t)
	targetClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	controller := &SecretSyncController{}
	replicatedSecret := secureReplicatedSecret(t)
	source := corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "source-secret",
			Namespace: "source",
			Labels: map[string]string{
				"app":                         "database",
				coreapi.ReplicatedSecretLabel: "forged",
			},
			Annotations: map[string]string{
				coreapi.ResourceHashAnnotation:         utils.DeepHashString(map[string][]byte{"key": []byte("value")}),
				api.ReplicatedSecretOwnerUIDAnnotation: "forged",
			},
		},
		Data: map[string][]byte{"key": []byte("value")},
	}
	target := api.ReplicationTarget{Namespace: "target"}

	err := controller.syncSecretsToTarget(
		ctx,
		[]corev1.Secret{source},
		replicatedSecret,
		target,
		targetClient,
		logr.Discard(),
	)
	require.NoError(t, err)

	copied := &corev1.Secret{}
	require.NoError(t, targetClient.Get(ctx, types.NamespacedName{Name: source.Name, Namespace: "target"}, copied))
	assert.Equal(t, replicatedSecretLabel(replicatedSecret.Namespace, replicatedSecret.Name), copied.Labels[coreapi.ReplicatedSecretLabel])
	assert.Equal(t, string(replicatedSecret.UID), copied.Annotations[api.ReplicatedSecretOwnerUIDAnnotation])
}

func TestSyncSecretsToTargetRefusesUnownedDestination(t *testing.T) {
	ctx := context.Background()
	scheme := replicationTestScheme(t)
	existing := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "source-secret",
			Namespace: "target",
		},
		Data: map[string][]byte{"key": []byte("do-not-overwrite")},
	}
	targetClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(existing).Build()
	controller := &SecretSyncController{}
	replicatedSecret := secureReplicatedSecret(t)
	source := corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "source-secret",
			Namespace:   "source",
			Annotations: map[string]string{coreapi.ResourceHashAnnotation: "new-hash"},
		},
		Data: map[string][]byte{"key": []byte("new-value")},
	}

	err := controller.syncSecretsToTarget(
		ctx,
		[]corev1.Secret{source},
		replicatedSecret,
		api.ReplicationTarget{Namespace: "target"},
		targetClient,
		logr.Discard(),
	)
	require.EqualError(t, err, `refusing to overwrite Secret target/source-secret not owned by ReplicatedSecret source/replication`)

	current := &corev1.Secret{}
	require.NoError(t, targetClient.Get(ctx, types.NamespacedName{Name: existing.Name, Namespace: existing.Namespace}, current))
	assert.Equal(t, existing.Data, current.Data)
}

func TestSyncSecretsToTargetAdoptsSelectorMatchedUnownedSecret(t *testing.T) {
	ctx := context.Background()
	scheme := replicationTestScheme(t)
	replicatedSecret := secureReplicatedSecret(t)
	existing := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "source-secret",
			Namespace: "target",
			Labels:    map[string]string{"app": "database"},
		},
		Data: map[string][]byte{"key": []byte("value")},
	}
	targetClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(existing).Build()
	controller := &SecretSyncController{}
	source := corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "source-secret",
			Namespace: "source",
			Labels:    map[string]string{"app": "database"},
			Annotations: map[string]string{
				coreapi.ResourceHashAnnotation: utils.DeepHashString(map[string][]byte{"key": []byte("value")}),
			},
		},
		Data: map[string][]byte{"key": []byte("value")},
	}

	err := controller.syncSecretsToTarget(
		ctx,
		[]corev1.Secret{source},
		replicatedSecret,
		api.ReplicationTarget{Namespace: "target"},
		targetClient,
		logr.Discard(),
	)
	require.NoError(t, err)

	adopted := &corev1.Secret{}
	require.NoError(t, targetClient.Get(ctx, types.NamespacedName{Name: existing.Name, Namespace: existing.Namespace}, adopted))
	assert.Equal(t, replicatedSecretLabel(replicatedSecret.Namespace, replicatedSecret.Name), adopted.Labels[coreapi.ReplicatedSecretLabel])
	assert.Equal(t, string(replicatedSecret.UID), adopted.Annotations[api.ReplicatedSecretOwnerUIDAnnotation])
}

func TestSyncSecretsToTargetRefusesDestinationFromPreviousReplicatedSecretUID(t *testing.T) {
	ctx := context.Background()
	scheme := replicationTestScheme(t)
	replicatedSecret := secureReplicatedSecret(t)
	existing := destinationSecret(
		replicatedSecret,
		"target",
		"source-secret",
		types.UID("previous-replication-uid"),
	)
	existing.Data = map[string][]byte{"key": []byte("do-not-overwrite")}
	targetClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(existing).Build()
	controller := &SecretSyncController{}
	source := corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:        "source-secret",
			Namespace:   "source",
			Annotations: map[string]string{coreapi.ResourceHashAnnotation: "new-hash"},
		},
		Data: map[string][]byte{"key": []byte("new-value")},
	}

	err := controller.syncSecretsToTarget(
		ctx,
		[]corev1.Secret{source},
		replicatedSecret,
		api.ReplicationTarget{Namespace: "target"},
		targetClient,
		logr.Discard(),
	)
	require.EqualError(t, err, `refusing to overwrite Secret target/source-secret not owned by ReplicatedSecret source/replication`)

	current := &corev1.Secret{}
	require.NoError(t, targetClient.Get(ctx, types.NamespacedName{Name: existing.Name, Namespace: existing.Namespace}, current))
	assert.Equal(t, existing.Data, current.Data)
}

func TestCleanupSecretsIsNamespaceScopedAndUIDBound(t *testing.T) {
	ctx := context.Background()
	scheme := replicationTestScheme(t)
	replicatedSecret := secureReplicatedSecret(t)
	owned := destinationSecret(replicatedSecret, "target", "owned", replicatedSecret.UID)
	stale := destinationSecret(replicatedSecret, "target", "stale", types.UID("old-uid"))
	otherNamespace := destinationSecret(replicatedSecret, "other", "other", replicatedSecret.UID)
	targetClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(owned, stale, otherNamespace).Build()
	controller := &SecretSyncController{}

	err := controller.cleanupSecretsInTarget(
		ctx,
		replicatedSecret,
		api.ReplicationTarget{Namespace: "target"},
		targetClient,
		logr.Discard(),
	)
	require.NoError(t, err)

	assert.True(t, isNotFound(t, targetClient, types.NamespacedName{Name: owned.Name, Namespace: owned.Namespace}))
	assert.False(t, isNotFound(t, targetClient, types.NamespacedName{Name: stale.Name, Namespace: stale.Namespace}))
	assert.False(t, isNotFound(t, targetClient, types.NamespacedName{Name: otherNamespace.Name, Namespace: otherNamespace.Namespace}))
}

func TestUnstampedReplicatedSecretPerformsNoSecretAccess(t *testing.T) {
	ctx := context.Background()
	scheme := replicationTestScheme(t)
	replicatedSecret := secureReplicatedSecret(t)
	replicatedSecret.Annotations = nil
	controller, countingClient, _ := securityTestController(t, scheme, replicatedSecret)

	err := reconcileSecurityTestResource(ctx, controller, replicatedSecret)
	require.NoError(t, err)
	assert.Zero(t, countingClient.secretAccesses)
}

func TestDisallowedRemoteRoutePerformsNoSecretAccess(t *testing.T) {
	ctx := context.Background()
	scheme := replicationTestScheme(t)
	replicatedSecret := secureReplicatedSecret(t)
	replicatedSecret.Spec.ReplicationTargets[0].K8sContextName = "data-plane"
	replicatedSecret.Finalizers = []string{replicatedResourceFinalizer}
	require.NoError(t, api.SetReplicatedSecretSpecHash(replicatedSecret))
	controller, countingClient, _ := securityTestController(t, scheme, replicatedSecret)
	controller.ClientCache.AddClient("data-plane", countingClient)

	err := reconcileSecurityTestResource(ctx, controller, replicatedSecret)
	require.EqualError(t, err, `remote Secret replication route "source" -> "target" is not allowed for context "data-plane"`)
	assert.Zero(t, countingClient.secretAccesses)
}

func TestInvalidDeletingReplicatedSecretRemovesFinalizerWithoutSecretAccess(t *testing.T) {
	ctx := context.Background()
	scheme := replicationTestScheme(t)
	replicatedSecret := secureReplicatedSecret(t)
	replicatedSecret.Annotations = nil
	now := metav1.Now()
	replicatedSecret.DeletionTimestamp = &now
	replicatedSecret.Finalizers = []string{replicatedResourceFinalizer}
	controller, countingClient, baseClient := securityTestController(t, scheme, replicatedSecret)

	err := reconcileSecurityTestResource(ctx, controller, replicatedSecret)
	require.NoError(t, err)
	assert.Zero(t, countingClient.secretAccesses)

	current := &api.ReplicatedSecret{}
	err = baseClient.Get(ctx, types.NamespacedName{
		Name:      replicatedSecret.Name,
		Namespace: replicatedSecret.Namespace,
	}, current)
	if !apierrors.IsNotFound(err) {
		require.NoError(t, err)
		assert.NotContains(t, current.Finalizers, replicatedResourceFinalizer)
	}
}

func securityTestController(
	t *testing.T,
	scheme *runtime.Scheme,
	replicatedSecret *api.ReplicatedSecret,
) (*SecretSyncController, *secretAccessCountingClient, client.Client) {
	t.Helper()
	baseClient := fake.NewClientBuilder().WithScheme(scheme).WithObjects(replicatedSecret).Build()
	countingClient := &secretAccessCountingClient{Client: baseClient}
	controller := &SecretSyncController{
		ReconcilerConfig: config.InitConfig(),
		ClientCache:      clientcache.New(countingClient, countingClient, scheme),
		selectors:        make(map[types.NamespacedName]labels.Selector),
	}
	return controller, countingClient, baseClient
}

func reconcileSecurityTestResource(
	ctx context.Context,
	controller *SecretSyncController,
	replicatedSecret *api.ReplicatedSecret,
) error {
	_, err := controller.Reconcile(ctx, ctrl.Request{
		NamespacedName: types.NamespacedName{
			Name:      replicatedSecret.Name,
			Namespace: replicatedSecret.Namespace,
		},
	})
	return err
}

func replicationTestScheme(t *testing.T) *runtime.Scheme {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, api.AddToScheme(scheme))
	return scheme
}

func secureReplicatedSecret(t *testing.T) *api.ReplicatedSecret {
	t.Helper()
	replicatedSecret := &api.ReplicatedSecret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "replication",
			Namespace: "source",
			UID:       types.UID("replication-uid"),
		},
		Spec: api.ReplicatedSecretSpec{
			Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "database"}},
			ReplicationTargets: []api.ReplicationTarget{
				{Namespace: "target"},
			},
		},
	}
	require.NoError(t, api.SetReplicatedSecretSpecHash(replicatedSecret))
	return replicatedSecret
}

func destinationSecret(
	replicatedSecret *api.ReplicatedSecret,
	namespace string,
	name string,
	ownerUID types.UID,
) *corev1.Secret {
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
		Name:      name,
		Namespace: namespace,
		Labels: map[string]string{
			coreapi.ReplicatedSecretLabel: replicatedSecretLabel(replicatedSecret.Namespace, replicatedSecret.Name),
		},
		Annotations: map[string]string{
			api.ReplicatedSecretOwnerUIDAnnotation: string(ownerUID),
		},
	}}
}

func isNotFound(t *testing.T, c client.Client, key types.NamespacedName) bool {
	t.Helper()
	err := c.Get(context.Background(), key, &corev1.Secret{})
	return apierrors.IsNotFound(err)
}

// Every Secret mutation path first reads a Secret or SecretList, so intercepting reads is
// sufficient to detect whether reconciliation crossed the no-I/O security boundary.
type secretAccessCountingClient struct {
	client.Client
	secretAccesses int
}

func (c *secretAccessCountingClient) countSecretAccess(obj any) {
	switch obj.(type) {
	case *corev1.Secret, *corev1.SecretList:
		c.secretAccesses++
	}
}

func (c *secretAccessCountingClient) Get(
	ctx context.Context,
	key client.ObjectKey,
	obj client.Object,
	opts ...client.GetOption,
) error {
	c.countSecretAccess(obj)
	return c.Client.Get(ctx, key, obj, opts...)
}

func (c *secretAccessCountingClient) List(
	ctx context.Context,
	list client.ObjectList,
	opts ...client.ListOption,
) error {
	c.countSecretAccess(list)
	return c.Client.List(ctx, list, opts...)
}
