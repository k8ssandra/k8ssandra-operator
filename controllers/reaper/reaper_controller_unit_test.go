package reaper

import (
	"context"
	"testing"
	"time"

	"github.com/go-logr/logr"
	cassdcapi "github.com/k8ssandra/cass-operator/apis/cassandra/v1beta1"
	reaperapi "github.com/k8ssandra/k8ssandra-operator/apis/reaper/v1alpha1"
	"github.com/k8ssandra/k8ssandra-operator/pkg/cassandra"
	"github.com/k8ssandra/k8ssandra-operator/pkg/config"
	"github.com/k8ssandra/k8ssandra-operator/pkg/encryption"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestReconcileDeploymentCreatesDesiredDeployment(t *testing.T) {
	testScheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(testScheme))
	require.NoError(t, appsv1.AddToScheme(testScheme))
	require.NoError(t, reaperapi.AddToScheme(testScheme))

	fakeClient := fake.NewClientBuilder().WithScheme(testScheme).Build()
	reconciler := &ReaperReconciler{
		ReconcilerConfig: &config.ReconcilerConfig{DefaultDelay: time.Second},
		Client:           fakeClient,
		Scheme:           testScheme,
		ImageRegistry:    getTestImageRegistry(),
	}
	actualReaper := newReaper("test")
	actualReaper.Spec.StorageType = reaperapi.StorageTypeCassandra
	actualReaper.Spec.DatacenterRef = reaperapi.CassandraDatacenterRef{}

	result, err := reconciler.reconcileDeployment(
		context.Background(),
		actualReaper,
		&cassdcapi.CassandraDatacenter{},
		logr.Discard(),
	)

	require.NoError(t, err)
	require.Equal(t, time.Second, result.RequeueAfter)
	deployment := &appsv1.Deployment{}
	require.NoError(t, fakeClient.Get(
		context.Background(),
		client.ObjectKey{Namespace: actualReaper.Namespace, Name: actualReaper.Name},
		deployment,
	))
}

func TestSetEncryptionSecretsVersion(t *testing.T) {
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{"k8ssandra.io/resource-hash": "old"}},
	}

	require.NoError(t, setEncryptionSecretsVersion(deployment, "secret-version"))

	require.Equal(t, "secret-version", deployment.Spec.Template.Annotations[cassandra.EncryptionSecretsVersionAnnotation])
	require.NotEmpty(t, deployment.Annotations["k8ssandra.io/resource-hash"])
	require.NotEqual(t, "old", deployment.Annotations["k8ssandra.io/resource-hash"])
}

func TestEncryptionSecretRequests(t *testing.T) {
	testScheme := runtime.NewScheme()
	require.NoError(t, reaperapi.AddToScheme(testScheme))
	selector := func(name string) *encryption.SecretKeySelector {
		return &encryption.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: name}}
	}
	matching := newReaper("test")
	matching.Name = "matching"
	matching.Spec.ClientEncryptionStores = &encryption.Stores{
		KeystoreSecretRef:   selector("encryption-secret"),
		TruststoreSecretRef: selector("truststore-secret"),
	}
	unrelated := newReaper("test")
	unrelated.Name = "unrelated"
	unrelated.Spec.ClientEncryptionStores = &encryption.Stores{
		KeystoreSecretRef:   selector("other-secret"),
		TruststoreSecretRef: selector("other-truststore-secret"),
	}
	external := newReaper("test")
	external.Name = "external"
	external.Spec.SecretsProvider = "external"
	external.Spec.ClientEncryptionStores = matching.Spec.ClientEncryptionStores.DeepCopy()

	reconciler := &ReaperReconciler{Client: fake.NewClientBuilder().
		WithScheme(testScheme).
		WithObjects(matching, unrelated, external).
		Build()}
	requests := reconciler.encryptionSecretRequests(context.Background(), &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Namespace: matching.Namespace, Name: "encryption-secret"},
	})

	require.Len(t, requests, 1)
	require.Equal(t, matching.Name, requests[0].Name)
	require.Equal(t, matching.Namespace, requests[0].Namespace)
}
