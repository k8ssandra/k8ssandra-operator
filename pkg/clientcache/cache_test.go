package clientcache

import (
	"testing"

	configapi "github.com/k8ssandra/k8ssandra-operator/apis/config/v1beta1"
	"github.com/stretchr/testify/assert"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestSecretReplicationPolicyIsExactAndFailClosed(t *testing.T) {
	scheme := runtime.NewScheme()
	remoteClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	cache := New(nil, nil, scheme)
	mappings := []configapi.SecretReplicationNamespaceMapping{
		{SourceNamespace: "source", TargetNamespace: "target"},
	}

	cache.AddClientWithSecretReplicationPolicy("data-plane", remoteClient, mappings)

	assert.True(t, cache.IsSecretReplicationAllowed("data-plane", "source", "target"))
	assert.False(t, cache.IsSecretReplicationAllowed("data-plane", "source", "other"))
	assert.False(t, cache.IsSecretReplicationAllowed("data-plane", "other", "target"))
	assert.False(t, cache.IsSecretReplicationAllowed("unknown", "source", "target"))

	mappings[0].TargetNamespace = "mutated-after-registration"
	assert.True(t, cache.IsSecretReplicationAllowed("data-plane", "source", "target"))
	assert.False(t, cache.IsSecretReplicationAllowed("data-plane", "source", "mutated-after-registration"))
}

func TestClientWithoutSecretReplicationPolicyDeniesAllRoutes(t *testing.T) {
	scheme := runtime.NewScheme()
	remoteClient := fake.NewClientBuilder().WithScheme(scheme).Build()
	cache := New(nil, nil, scheme)

	cache.AddClient("data-plane", remoteClient)

	assert.False(t, cache.IsSecretReplicationAllowed("data-plane", "source", "target"))
}
