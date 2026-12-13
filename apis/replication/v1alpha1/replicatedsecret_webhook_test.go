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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"

	configapi "github.com/k8ssandra/k8ssandra-operator/apis/config/v1beta1"
	"github.com/k8ssandra/k8ssandra-operator/pkg/clientcache"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	admissionv1 "k8s.io/api/admission/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

func TestReplicatedSecretAuthorizerChecksSourceAndLocalTargetVerbs(t *testing.T) {
	reviewer := &recordingSubjectAccessReviewer{allowed: true}
	authorizer := replicatedSecretAuthorizer{
		subjectAccessReviews: reviewer,
		clientCache:          clientcache.New(nil, nil, runtime.NewScheme()),
	}
	replicatedSecret := replicatedSecretForValidation(
		&metav1.LabelSelector{MatchLabels: map[string]string{"app": "database"}},
		ReplicationTarget{Namespace: "target"},
	)

	err := authorizer.authorize(
		context.Background(),
		authenticationv1.UserInfo{Username: "alice", UID: "alice-uid", Groups: []string{"developers"}},
		replicatedSecret,
	)

	require.NoError(t, err)
	assert.ElementsMatch(t, []string{
		"list:source",
		"update:source",
		"get:target",
		"list:target",
		"create:target",
		"update:target",
		"delete:target",
	}, reviewer.reviewedAttributes())
	for _, review := range reviewer.reviews {
		assert.Equal(t, "alice", review.Spec.User)
		assert.Equal(t, "alice-uid", review.Spec.UID)
		assert.Equal(t, []string{"developers"}, review.Spec.Groups)
		assert.Equal(t, "", review.Spec.ResourceAttributes.Group)
		assert.Equal(t, "secrets", review.Spec.ResourceAttributes.Resource)
	}
}

func TestReplicatedSecretAuthorizerFailsClosed(t *testing.T) {
	validSecret := replicatedSecretForValidation(
		&metav1.LabelSelector{MatchLabels: map[string]string{"app": "database"}},
		ReplicationTarget{Namespace: "target"},
	)

	tests := []struct {
		name        string
		userInfo    authenticationv1.UserInfo
		reviewer    *recordingSubjectAccessReviewer
		errorString string
	}{
		{
			name:        "missing identity",
			userInfo:    authenticationv1.UserInfo{},
			reviewer:    &recordingSubjectAccessReviewer{allowed: true},
			errorString: "admission request has no authenticated username",
		},
		{
			name:        "review denial",
			userInfo:    authenticationv1.UserInfo{Username: "alice"},
			reviewer:    &recordingSubjectAccessReviewer{allowed: false, reason: "RBAC denied"},
			errorString: `user "alice" is not authorized to list Secrets in namespace "source": RBAC denied`,
		},
		{
			name:        "review error",
			userInfo:    authenticationv1.UserInfo{Username: "alice"},
			reviewer:    &recordingSubjectAccessReviewer{err: errors.New("API unavailable")},
			errorString: `review user "alice" access to list Secrets in namespace "source": API unavailable`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			authorizer := replicatedSecretAuthorizer{
				subjectAccessReviews: tt.reviewer,
				clientCache:          clientcache.New(nil, nil, runtime.NewScheme()),
			}

			err := authorizer.authorize(context.Background(), tt.userInfo, validSecret)

			require.EqualError(t, err, tt.errorString)
		})
	}
}

func TestReplicatedSecretAuthorizerRequiresExactRemoteRoute(t *testing.T) {
	cache := clientcache.New(nil, nil, runtime.NewScheme())
	cache.AddClientWithSecretReplicationPolicy(
		"data-plane",
		nil,
		[]configapi.SecretReplicationNamespaceMapping{
			{SourceNamespace: "source", TargetNamespace: "allowed-target"},
		},
	)
	authorizer := replicatedSecretAuthorizer{
		subjectAccessReviews: &recordingSubjectAccessReviewer{allowed: true},
		clientCache:          cache,
	}
	userInfo := authenticationv1.UserInfo{Username: "alice"}

	allowed := replicatedSecretForValidation(
		&metav1.LabelSelector{MatchLabels: map[string]string{"app": "database"}},
		ReplicationTarget{K8sContextName: "data-plane", Namespace: "allowed-target"},
	)
	require.NoError(t, authorizer.authorize(context.Background(), userInfo, allowed))

	denied := allowed.DeepCopy()
	denied.Spec.ReplicationTargets[0].Namespace = "other-target"
	err := authorizer.authorize(context.Background(), userInfo, denied)
	require.EqualError(
		t,
		err,
		`remote Secret replication route "source" -> "other-target" is not allowed for context "data-plane"`,
	)
}

func TestReplicatedSecretAdmissionMutatesAndValidatesSpecHash(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, AddToScheme(scheme))
	reviewer := &recordingSubjectAccessReviewer{allowed: true}
	authorizer := &replicatedSecretAuthorizer{
		subjectAccessReviews: reviewer,
		clientCache:          clientcache.New(nil, nil, scheme),
	}
	replicatedSecret := replicatedSecretForValidation(
		&metav1.LabelSelector{MatchLabels: map[string]string{"app": "database"}},
		ReplicationTarget{Namespace: "target"},
	)
	replicatedSecret.Annotations = map[string]string{ReplicatedSecretSpecHashAnnotation: "forged"}
	raw, err := json.Marshal(replicatedSecret)
	require.NoError(t, err)
	req := admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
		Namespace: "source",
		Name:      "replication",
		Operation: admissionv1.Create,
		Object:    runtime.RawExtension{Raw: raw},
		UserInfo:  authenticationv1.UserInfo{Username: "alice"},
	}}

	mutator := replicatedSecretAdmissionHandler{
		decoder:    admission.NewDecoder(scheme),
		authorizer: authorizer,
		mutate:     true,
	}
	mutation := mutator.Handle(context.Background(), req)
	require.True(t, mutation.Allowed)
	patchJSON, err := json.Marshal(mutation.Patches)
	require.NoError(t, err)
	expectedHash, err := ReplicatedSecretSpecHash(replicatedSecret.Spec)
	require.NoError(t, err)
	assert.Contains(t, string(patchJSON), expectedHash)
	assert.NotContains(t, string(patchJSON), "forged")

	require.NoError(t, SetReplicatedSecretSpecHash(replicatedSecret))
	raw, err = json.Marshal(replicatedSecret)
	require.NoError(t, err)
	req.Object.Raw = raw
	validator := replicatedSecretAdmissionHandler{
		decoder:    admission.NewDecoder(scheme),
		authorizer: authorizer,
	}
	validation := validator.Handle(context.Background(), req)
	assert.True(t, validation.Allowed)

	replicatedSecret.Spec.ReplicationTargets[0].Namespace = "changed"
	raw, err = json.Marshal(replicatedSecret)
	require.NoError(t, err)
	req.Object.Raw = raw
	stale := validator.Handle(context.Background(), req)
	assert.False(t, stale.Allowed)
	assert.Contains(t, stale.Result.Message, "authorized spec hash is missing or stale")
}

func TestReplicatedSecretAdmissionAuthorizesDelete(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, AddToScheme(scheme))
	replicatedSecret := replicatedSecretForValidation(
		&metav1.LabelSelector{MatchLabels: map[string]string{"app": "database"}},
		ReplicationTarget{Namespace: "target"},
	)
	require.NoError(t, SetReplicatedSecretSpecHash(replicatedSecret))
	raw, err := json.Marshal(replicatedSecret)
	require.NoError(t, err)
	req := admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
		Namespace: "source",
		Name:      "replication",
		Operation: admissionv1.Delete,
		OldObject: runtime.RawExtension{Raw: raw},
		UserInfo:  authenticationv1.UserInfo{Username: "alice"},
	}}

	tests := []struct {
		name        string
		reviewer    *recordingSubjectAccessReviewer
		allowed     bool
		errorString string
	}{
		{
			name:     "allowed",
			reviewer: &recordingSubjectAccessReviewer{allowed: true},
			allowed:  true,
		},
		{
			name: "denied without destination delete permission",
			reviewer: &recordingSubjectAccessReviewer{
				allowed:          true,
				deniedAttributes: map[string]string{"delete:target": "RBAC denied"},
			},
			errorString: `user "alice" is not authorized to delete Secrets in namespace "target": RBAC denied`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := replicatedSecretAdmissionHandler{
				decoder: admission.NewDecoder(scheme),
				authorizer: &replicatedSecretAuthorizer{
					subjectAccessReviews: tt.reviewer,
					clientCache:          clientcache.New(nil, nil, scheme),
				},
			}

			response := handler.Handle(context.Background(), req)

			assert.Equal(t, tt.allowed, response.Allowed)
			if tt.errorString != "" {
				assert.Equal(t, tt.errorString, response.Result.Message)
			}
			assert.Contains(t, tt.reviewer.reviewedAttributes(), "delete:target")
		})
	}
}

func TestReplicatedSecretAdmissionRestrictsFinalizerAuthorizationBypass(t *testing.T) {
	scheme := runtime.NewScheme()
	require.NoError(t, AddToScheme(scheme))
	now := metav1.Now()
	oldObject := replicatedSecretForValidation(
		&metav1.LabelSelector{MatchLabels: map[string]string{"app": "database"}},
		ReplicationTarget{K8sContextName: "unavailable", Namespace: "target"},
	)
	oldObject.DeletionTimestamp = &now
	oldObject.Finalizers = []string{"replicatedresource.k8ssandra.io/finalizer"}
	newObject := oldObject.DeepCopy()
	newObject.Finalizers = nil
	oldRaw, err := json.Marshal(oldObject)
	require.NoError(t, err)
	newRaw, err := json.Marshal(newObject)
	require.NoError(t, err)
	req := admission.Request{AdmissionRequest: admissionv1.AdmissionRequest{
		Namespace: "source",
		Name:      "replication",
		Operation: admissionv1.Update,
		Object:    runtime.RawExtension{Raw: newRaw},
		OldObject: runtime.RawExtension{Raw: oldRaw},
		UserInfo:  authenticationv1.UserInfo{Username: "system:serviceaccount:operators:k8ssandra-operator"},
	}}
	authorizer := &replicatedSecretAuthorizer{
		subjectAccessReviews: &recordingSubjectAccessReviewer{allowed: false},
		clientCache:          clientcache.New(nil, nil, scheme),
	}
	operatorUsername := "system:serviceaccount:operators:k8ssandra-operator"

	for _, mutate := range []bool{true, false} {
		handler := replicatedSecretAdmissionHandler{
			decoder:                 admission.NewDecoder(scheme),
			authorizer:              authorizer,
			mutate:                  mutate,
			finalizerBypassUsername: operatorUsername,
		}
		response := handler.Handle(context.Background(), req)
		assert.True(t, response.Allowed)
		assert.Empty(t, response.Patches)
	}

	req.UserInfo.Username = "alice"
	response := (&replicatedSecretAdmissionHandler{
		decoder:                 admission.NewDecoder(scheme),
		authorizer:              authorizer,
		finalizerBypassUsername: operatorUsername,
	}).Handle(context.Background(), req)
	assert.False(t, response.Allowed)
	assert.Contains(t, response.Result.Message, `user "alice" is not authorized`)

	req.UserInfo.Username = operatorUsername
	changed := newObject.DeepCopy()
	changed.Spec.ReplicationTargets[0].Namespace = "changed"
	req.Object.Raw, err = json.Marshal(changed)
	require.NoError(t, err)
	response = (&replicatedSecretAdmissionHandler{
		decoder:                 admission.NewDecoder(scheme),
		authorizer:              authorizer,
		finalizerBypassUsername: operatorUsername,
	}).Handle(context.Background(), req)
	assert.False(t, response.Allowed)
}

type recordingSubjectAccessReviewer struct {
	allowed          bool
	reason           string
	err              error
	deniedAttributes map[string]string
	reviews          []*authorizationv1.SubjectAccessReview
}

func (r *recordingSubjectAccessReviewer) Create(
	_ context.Context,
	review *authorizationv1.SubjectAccessReview,
	_ metav1.CreateOptions,
) (*authorizationv1.SubjectAccessReview, error) {
	r.reviews = append(r.reviews, review.DeepCopy())
	if r.err != nil {
		return nil, r.err
	}
	response := review.DeepCopy()
	response.Status.Allowed = r.allowed
	response.Status.Reason = r.reason
	attribute := response.Spec.ResourceAttributes
	attributeKey := fmt.Sprintf("%s:%s", attribute.Verb, attribute.Namespace)
	if reason, denied := r.deniedAttributes[attributeKey]; denied {
		response.Status.Allowed = false
		response.Status.Reason = reason
	}
	return response, nil
}

func (r *recordingSubjectAccessReviewer) reviewedAttributes() []string {
	attributes := make([]string, 0, len(r.reviews))
	for _, review := range r.reviews {
		attr := review.Spec.ResourceAttributes
		attributes = append(attributes, fmt.Sprintf("%s:%s", attr.Verb, attr.Namespace))
	}
	return attributes
}
