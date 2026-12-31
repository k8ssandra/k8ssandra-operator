/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1alpha1

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestValidateReplicatedSecret(t *testing.T) {
	tests := []struct {
		name        string
		secret      *ReplicatedSecret
		errorString string
	}{
		{
			name: "accepts explicit selector and remote target",
			secret: replicatedSecretForValidation(
				&metav1.LabelSelector{MatchLabels: map[string]string{"app": "database"}},
				ReplicationTarget{K8sContextName: "data-plane", Namespace: "target"},
			),
		},
		{
			name: "rejects missing selector",
			secret: replicatedSecretForValidation(
				nil,
				ReplicationTarget{K8sContextName: "data-plane", Namespace: "target"},
			),
			errorString: "spec.selector must be explicit",
		},
		{
			name: "rejects empty selector",
			secret: replicatedSecretForValidation(
				&metav1.LabelSelector{},
				ReplicationTarget{K8sContextName: "data-plane", Namespace: "target"},
			),
			errorString: "spec.selector must select an explicit, non-empty label set",
		},
		{
			name:        "rejects missing targets",
			secret:      replicatedSecretForValidation(&metav1.LabelSelector{MatchLabels: map[string]string{"app": "database"}}),
			errorString: "spec.replicationTargets must contain at least one target",
		},
		{
			name: "rejects duplicate resolved targets",
			secret: replicatedSecretForValidation(
				&metav1.LabelSelector{MatchLabels: map[string]string{"app": "database"}},
				ReplicationTarget{K8sContextName: "data-plane"},
				ReplicationTarget{K8sContextName: "data-plane", Namespace: "source"},
			),
			errorString: "spec.replicationTargets[1] duplicates spec.replicationTargets[0]",
		},
		{
			name: "rejects a local no-op target",
			secret: replicatedSecretForValidation(
				&metav1.LabelSelector{MatchLabels: map[string]string{"app": "database"}},
				ReplicationTarget{},
			),
			errorString: "spec.replicationTargets[0] resolves to the source Secret and has no effect",
		},
		{
			name: "accepts a local target with a prefix",
			secret: replicatedSecretForValidation(
				&metav1.LabelSelector{MatchLabels: map[string]string{"app": "database"}},
				ReplicationTarget{TargetPrefix: "copied-"},
			),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateReplicatedSecret(tt.secret)
			if tt.errorString == "" {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, tt.errorString)
		})
	}
}

func TestReplicatedSecretSpecHash(t *testing.T) {
	first := replicatedSecretForValidation(
		&metav1.LabelSelector{MatchLabels: map[string]string{"app": "database", "tier": "backend"}},
		ReplicationTarget{
			K8sContextName: "data-plane",
			Namespace:      "target",
			AddLabels:      map[string]string{"b": "2", "a": "1"},
		},
	)
	second := replicatedSecretForValidation(
		&metav1.LabelSelector{MatchLabels: map[string]string{"tier": "backend", "app": "database"}},
		ReplicationTarget{
			K8sContextName: "data-plane",
			Namespace:      "target",
			AddLabels:      map[string]string{"a": "1", "b": "2"},
		},
	)

	firstHash, err := ReplicatedSecretSpecHash(first.Spec)
	require.NoError(t, err)
	secondHash, err := ReplicatedSecretSpecHash(second.Spec)
	require.NoError(t, err)
	assert.Equal(t, firstHash, secondHash)

	require.NoError(t, SetReplicatedSecretSpecHash(first))
	assert.Equal(t, firstHash, first.Annotations[ReplicatedSecretSpecHashAnnotation])
	assert.True(t, HasValidReplicatedSecretSpecHash(first))

	first.Spec.ReplicationTargets[0].Namespace = "changed"
	assert.False(t, HasValidReplicatedSecretSpecHash(first))
}

func replicatedSecretForValidation(selector *metav1.LabelSelector, targets ...ReplicationTarget) *ReplicatedSecret {
	return &ReplicatedSecret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "replication",
			Namespace: "source",
		},
		Spec: ReplicatedSecretSpec{
			Selector:           selector,
			ReplicationTargets: targets,
		},
	}
}
