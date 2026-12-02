/*
Copyright 2021.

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

package v1beta1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// EDIT THIS FILE!  THIS IS SCAFFOLDING FOR YOU TO OWN!
// NOTE: json tags are required.  Any new fields you add must have json tags for the fields to be serialized.

// ClientConfigSpec defines the desired state of KubeConfig
type ClientConfigSpec struct {
	// ContextName allows to override the object name for context-name. If not set, the ClientConfig.Name is used as context name
	// +kubebuilder:validation:optional
	ContextName string `json:"contextName,omitempty"`

	// KubeConfigSecret should reference an existing secret; the actual configuration will be read from
	// this secret's "kubeconfig" key.
	KubeConfigSecret corev1.LocalObjectReference `json:"kubeConfigSecret,omitempty"`

	// SecretReplication defines the namespace routes that may receive replicated Secrets through this context.
	// If omitted or empty, Secret replication to this context is denied.
	// +optional
	SecretReplication *SecretReplicationPolicy `json:"secretReplication,omitempty"`
}

// SecretReplicationPolicy contains the exact remote namespace routes allowed for a ClientConfig.
type SecretReplicationPolicy struct {
	// NamespaceMappings contains exact source-to-target namespace routes. Wildcards are not supported.
	// +optional
	NamespaceMappings []SecretReplicationNamespaceMapping `json:"namespaceMappings,omitempty"`
}

// SecretReplicationNamespaceMapping permits Secret replication from one control-plane namespace to one
// namespace in the remote context.
type SecretReplicationNamespaceMapping struct {
	// SourceNamespace is the namespace containing the ReplicatedSecret and source Secrets.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	SourceNamespace string `json:"sourceNamespace"`

	// TargetNamespace is the namespace that may receive replicated Secrets.
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	TargetNamespace string `json:"targetNamespace"`
}

//+kubebuilder:object:root=true

// ClientConfig is the Schema for the kubeconfigs API
type ClientConfig struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec ClientConfigSpec `json:"spec,omitempty"`
}

func (c *ClientConfig) GetContextName() string {
	if c.Spec.ContextName == "" {
		return c.Name
	}
	return c.Spec.ContextName
}

//+kubebuilder:object:root=true

// ClientConfigList contains a list of KubeConfig
type ClientConfigList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []ClientConfig `json:"items"`
}
