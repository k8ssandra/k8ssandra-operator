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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

// ResolveReplicationTargetNamespace applies the API's namespace defaulting rule.
func ResolveReplicationTargetNamespace(replicatedSecretNamespace string, target ReplicationTarget) string {
	if target.Namespace != "" {
		return target.Namespace
	}

	return replicatedSecretNamespace
}

// ValidateReplicatedSecret verifies the security-sensitive invariants required before Secret access.
func ValidateReplicatedSecret(replicatedSecret *ReplicatedSecret) error {
	if replicatedSecret.Spec.Selector == nil {
		return fmt.Errorf("spec.selector must be explicit")
	}
	if len(replicatedSecret.Spec.Selector.MatchLabels) == 0 &&
		len(replicatedSecret.Spec.Selector.MatchExpressions) == 0 {
		return fmt.Errorf("spec.selector must select an explicit, non-empty label set")
	}

	_, err := metav1.LabelSelectorAsSelector(replicatedSecret.Spec.Selector)
	if err != nil {
		return fmt.Errorf("spec.selector is invalid: %w", err)
	}

	if len(replicatedSecret.Spec.ReplicationTargets) == 0 {
		return fmt.Errorf("spec.replicationTargets must contain at least one target")
	}

	seen := make(map[string]int, len(replicatedSecret.Spec.ReplicationTargets))
	for i, target := range replicatedSecret.Spec.ReplicationTargets {
		targetNamespace := ResolveReplicationTargetNamespace(replicatedSecret.Namespace, target)
		if targetNamespace == "" {
			return fmt.Errorf("spec.replicationTargets[%d].namespace cannot resolve to an empty namespace", i)
		}
		if errors := validation.IsDNS1123Label(targetNamespace); len(errors) > 0 {
			return fmt.Errorf("spec.replicationTargets[%d].namespace %q is invalid: %s", i, targetNamespace, strings.Join(errors, "; "))
		}
		if target.K8sContextName == "" &&
			targetNamespace == replicatedSecret.Namespace &&
			target.TargetPrefix == "" {
			return fmt.Errorf("spec.replicationTargets[%d] resolves to the source Secret and has no effect", i)
		}

		key := target.K8sContextName + "\x00" + targetNamespace + "\x00" + target.TargetPrefix
		if previous, duplicate := seen[key]; duplicate {
			return fmt.Errorf("spec.replicationTargets[%d] duplicates spec.replicationTargets[%d]", i, previous)
		}
		seen[key] = i
	}

	return nil
}

// ReplicatedSecretSpecHash returns a stable digest of the complete desired replication spec.
func ReplicatedSecretSpecHash(spec ReplicatedSecretSpec) (string, error) {
	data, err := json.Marshal(spec)
	if err != nil {
		return "", fmt.Errorf("marshal ReplicatedSecret spec: %w", err)
	}

	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// SetReplicatedSecretSpecHash records the current spec digest on the object.
func SetReplicatedSecretSpecHash(replicatedSecret *ReplicatedSecret) error {
	hash, err := ReplicatedSecretSpecHash(replicatedSecret.Spec)
	if err != nil {
		return err
	}

	if replicatedSecret.Annotations == nil {
		replicatedSecret.Annotations = make(map[string]string)
	}
	replicatedSecret.Annotations[ReplicatedSecretSpecHashAnnotation] = hash
	return nil
}

// HasValidReplicatedSecretSpecHash reports whether admission attested the object's current spec.
func HasValidReplicatedSecretSpecHash(replicatedSecret *ReplicatedSecret) bool {
	expected, err := ReplicatedSecretSpecHash(replicatedSecret.Spec)
	if err != nil {
		return false
	}

	return replicatedSecret.Annotations[ReplicatedSecretSpecHashAnnotation] == expected
}
