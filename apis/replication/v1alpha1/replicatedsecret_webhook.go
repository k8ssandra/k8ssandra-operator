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
	"fmt"
	"net/http"
	"os"
	"reflect"

	"github.com/k8ssandra/k8ssandra-operator/pkg/clientcache"
	admissionv1 "k8s.io/api/admission/v1"
	authenticationv1 "k8s.io/api/authentication/v1"
	authorizationv1 "k8s.io/api/authorization/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	authorizationclientv1 "k8s.io/client-go/kubernetes/typed/authorization/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/webhook"
	"sigs.k8s.io/controller-runtime/pkg/webhook/admission"
)

const (
	mutateReplicatedSecretPath   = "/mutate-replication-k8ssandra-io-v1alpha1-replicatedsecret"
	validateReplicatedSecretPath = "/validate-replication-k8ssandra-io-v1alpha1-replicatedsecret"
	operatorNamespaceEnvVar      = "OPERATOR_NAMESPACE"
	serviceAccountNameEnvVar     = "SERVICE_ACCOUNT_NAME"
)

// +kubebuilder:webhook:path=/mutate-replication-k8ssandra-io-v1alpha1-replicatedsecret,mutating=true,failurePolicy=fail,sideEffects=None,groups=replication.k8ssandra.io,resources=replicatedsecrets,verbs=create;update,versions=v1alpha1,name=mreplicatedsecret.kb.io,admissionReviewVersions=v1
// +kubebuilder:webhook:path=/validate-replication-k8ssandra-io-v1alpha1-replicatedsecret,mutating=false,failurePolicy=fail,sideEffects=None,groups=replication.k8ssandra.io,resources=replicatedsecrets,verbs=create;update;delete,versions=v1alpha1,name=vreplicatedsecret.kb.io,admissionReviewVersions=v1

// SetupReplicatedSecretWebhookWithManager registers admission handlers that authorize every
// ReplicatedSecret create, update, and delete, and attest create and update requests.
func SetupReplicatedSecretWebhookWithManager(mgr ctrl.Manager, cache *clientcache.ClientCache) error {
	authorizationClient, err := authorizationclientv1.NewForConfig(mgr.GetConfig())
	if err != nil {
		return fmt.Errorf("create authorization client for ReplicatedSecret webhook: %w", err)
	}

	authorizer := &replicatedSecretAuthorizer{
		subjectAccessReviews: authorizationClient.SubjectAccessReviews(),
		clientCache:          cache,
	}
	decoder := admission.NewDecoder(mgr.GetScheme())
	finalizerBypassUsername := configuredOperatorServiceAccountUsername()
	newAdmission := func(mutate bool) *webhook.Admission {
		return &webhook.Admission{Handler: &replicatedSecretAdmissionHandler{
			decoder:                 decoder,
			authorizer:              authorizer,
			mutate:                  mutate,
			finalizerBypassUsername: finalizerBypassUsername,
		}}
	}

	mgr.GetWebhookServer().Register(
		mutateReplicatedSecretPath,
		newAdmission(true),
	)
	mgr.GetWebhookServer().Register(
		validateReplicatedSecretPath,
		newAdmission(false),
	)
	return nil
}

func configuredOperatorServiceAccountUsername() string {
	namespace := os.Getenv(operatorNamespaceEnvVar)
	serviceAccountName := os.Getenv(serviceAccountNameEnvVar)
	if namespace == "" || serviceAccountName == "" {
		return ""
	}
	return fmt.Sprintf("system:serviceaccount:%s:%s", namespace, serviceAccountName)
}

type subjectAccessReviewClient interface {
	Create(
		ctx context.Context,
		subjectAccessReview *authorizationv1.SubjectAccessReview,
		opts metav1.CreateOptions,
	) (*authorizationv1.SubjectAccessReview, error)
}

type replicatedSecretAuthorizer struct {
	subjectAccessReviews subjectAccessReviewClient
	clientCache          *clientcache.ClientCache
}

func (a *replicatedSecretAuthorizer) authorize(
	ctx context.Context,
	userInfo authenticationv1.UserInfo,
	replicatedSecret *ReplicatedSecret,
) error {
	if userInfo.Username == "" {
		return fmt.Errorf("admission request has no authenticated username")
	}

	for _, verb := range []string{"list", "update"} {
		if err := a.reviewSecretAccess(ctx, userInfo, verb, replicatedSecret.Namespace); err != nil {
			return err
		}
	}

	localNamespaces := make(map[string]struct{})
	for _, target := range replicatedSecret.Spec.ReplicationTargets {
		targetNamespace := ResolveReplicationTargetNamespace(replicatedSecret.Namespace, target)
		if target.K8sContextName == "" {
			localNamespaces[targetNamespace] = struct{}{}
			continue
		}
		if a.clientCache == nil ||
			!a.clientCache.IsSecretReplicationAllowed(
				target.K8sContextName,
				replicatedSecret.Namespace,
				targetNamespace,
			) {
			return fmt.Errorf(
				"remote Secret replication route %q -> %q is not allowed for context %q",
				replicatedSecret.Namespace,
				targetNamespace,
				target.K8sContextName,
			)
		}
	}

	for namespace := range localNamespaces {
		for _, verb := range []string{"get", "list", "create", "update", "delete"} {
			if err := a.reviewSecretAccess(ctx, userInfo, verb, namespace); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *replicatedSecretAuthorizer) reviewSecretAccess(
	ctx context.Context,
	userInfo authenticationv1.UserInfo,
	verb string,
	namespace string,
) error {
	review := &authorizationv1.SubjectAccessReview{
		Spec: authorizationv1.SubjectAccessReviewSpec{
			User:   userInfo.Username,
			UID:    userInfo.UID,
			Groups: append([]string(nil), userInfo.Groups...),
			Extra:  convertUserExtra(userInfo.Extra),
			ResourceAttributes: &authorizationv1.ResourceAttributes{
				Group:     "",
				Resource:  "secrets",
				Verb:      verb,
				Namespace: namespace,
			},
		},
	}
	response, err := a.subjectAccessReviews.Create(ctx, review, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf(
			"review user %q access to %s Secrets in namespace %q: %w",
			userInfo.Username,
			verb,
			namespace,
			err,
		)
	}
	if !response.Status.Allowed {
		reason := response.Status.Reason
		if reason == "" {
			reason = "access denied"
		}
		return fmt.Errorf(
			"user %q is not authorized to %s Secrets in namespace %q: %s",
			userInfo.Username,
			verb,
			namespace,
			reason,
		)
	}
	return nil
}

func convertUserExtra(extra map[string]authenticationv1.ExtraValue) map[string]authorizationv1.ExtraValue {
	if len(extra) == 0 {
		return nil
	}
	converted := make(map[string]authorizationv1.ExtraValue, len(extra))
	for key, value := range extra {
		converted[key] = authorizationv1.ExtraValue(append([]string(nil), value...))
	}
	return converted
}

type replicatedSecretAdmissionHandler struct {
	decoder                 admission.Decoder
	authorizer              *replicatedSecretAuthorizer
	mutate                  bool
	finalizerBypassUsername string
}

var _ admission.Handler = &replicatedSecretAdmissionHandler{}

func (h *replicatedSecretAdmissionHandler) Handle(
	ctx context.Context,
	req admission.Request,
) admission.Response {
	replicatedSecret := &ReplicatedSecret{}
	switch req.Operation {
	case admissionv1.Create, admissionv1.Update:
		if err := h.decoder.Decode(req, replicatedSecret); err != nil {
			return admission.Errored(http.StatusBadRequest, err)
		}
	case admissionv1.Delete:
		if h.mutate {
			return admission.Denied("ReplicatedSecret mutation does not accept delete requests")
		}
		if err := h.decoder.DecodeRaw(req.OldObject, replicatedSecret); err != nil {
			return admission.Errored(http.StatusBadRequest, err)
		}
	default:
		return admission.Denied("ReplicatedSecret admission only accepts create, update, and delete requests")
	}

	finalizerRemoval, err := h.isFinalizerOnlyRemoval(req, replicatedSecret)
	if err != nil {
		return admission.Errored(http.StatusBadRequest, err)
	}
	if finalizerRemoval &&
		h.finalizerBypassUsername != "" &&
		req.UserInfo.Username == h.finalizerBypassUsername {
		return admission.Allowed("allowing finalizer removal during deletion")
	}
	if err := ValidateReplicatedSecret(replicatedSecret); err != nil {
		return admission.Denied(err.Error())
	}
	if err := h.authorizer.authorize(ctx, req.UserInfo, replicatedSecret); err != nil {
		return admission.Denied(err.Error())
	}

	if req.Operation == admissionv1.Delete {
		return admission.Allowed("ReplicatedSecret deletion is authorized")
	}

	if h.mutate {
		if err := SetReplicatedSecretSpecHash(replicatedSecret); err != nil {
			return admission.Errored(http.StatusInternalServerError, err)
		}
		mutated, err := json.Marshal(replicatedSecret)
		if err != nil {
			return admission.Errored(http.StatusInternalServerError, err)
		}
		return admission.PatchResponseFromRaw(req.Object.Raw, mutated)
	}

	if !HasValidReplicatedSecretSpecHash(replicatedSecret) {
		return admission.Denied("authorized spec hash is missing or stale")
	}
	return admission.Allowed("ReplicatedSecret is authorized")
}

func (h *replicatedSecretAdmissionHandler) isFinalizerOnlyRemoval(
	req admission.Request,
	replicatedSecret *ReplicatedSecret,
) (bool, error) {
	if req.Operation != admissionv1.Update || replicatedSecret.DeletionTimestamp == nil {
		return false, nil
	}

	oldReplicatedSecret := &ReplicatedSecret{}
	if err := h.decoder.DecodeRaw(req.OldObject, oldReplicatedSecret); err != nil {
		return false, fmt.Errorf("decode old ReplicatedSecret: %w", err)
	}
	if oldReplicatedSecret.DeletionTimestamp == nil ||
		!onlyRemovesFinalizers(oldReplicatedSecret.Finalizers, replicatedSecret.Finalizers) {
		return false, nil
	}

	oldForComparison := oldReplicatedSecret.DeepCopy()
	newForComparison := replicatedSecret.DeepCopy()
	normalizeFinalizerOnlyUpdate(oldForComparison)
	normalizeFinalizerOnlyUpdate(newForComparison)
	return reflect.DeepEqual(oldForComparison, newForComparison), nil
}

func onlyRemovesFinalizers(oldFinalizers, newFinalizers []string) bool {
	if len(newFinalizers) >= len(oldFinalizers) {
		return false
	}

	remaining := make(map[string]int, len(oldFinalizers))
	for _, finalizer := range oldFinalizers {
		remaining[finalizer]++
	}
	for _, finalizer := range newFinalizers {
		if remaining[finalizer] == 0 {
			return false
		}
		remaining[finalizer]--
	}
	return true
}

func normalizeFinalizerOnlyUpdate(replicatedSecret *ReplicatedSecret) {
	replicatedSecret.Finalizers = nil
	replicatedSecret.ResourceVersion = ""
	replicatedSecret.Generation = 0
	replicatedSecret.ManagedFields = nil
}
