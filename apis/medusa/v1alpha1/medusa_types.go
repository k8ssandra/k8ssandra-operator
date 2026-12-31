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

package v1alpha1

import (
	"github.com/k8ssandra/k8ssandra-operator/pkg/encryption"
	"github.com/k8ssandra/k8ssandra-operator/pkg/images"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

// EDIT THIS FILE!  THIS IS SCAFFOLDING FOR YOU TO OWN!
// NOTE: json tags are required.  Any new fields you add must have json tags for the fields to be serialized.

type Storage struct {
	// The storage backend to use for the backups.
	// +kubebuilder:validation:Enum=google_storage;azure_blobs;s3;s3_compatible;s3_rgw;ibm_storage
	// +optional
	StorageProvider string `json:"storageProvider,omitempty"`

	// Type of credentials to use for authentication.
	// Can be "role-based", "credential-based" or empty.
	// +kubebuilder:validation:Enum=role-based;credential-based;
	// +optional
	CredentialsType string `json:"credentialsType,omitempty"`

	// Kubernetes Secret that stores the key file for the storage provider's API.
	// If using 'local' storage, this value is ignored.
	// +optional
	StorageSecretRef corev1.LocalObjectReference `json:"storageSecretRef,omitempty"`

	// The name of the bucket to use for the backups.
	// +optional
	BucketName string `json:"bucketName,omitempty"`

	// Name of the top level folder in the backup bucket.
	// If empty, the cluster name will be used.
	// +optional
	Prefix string `json:"prefix,omitempty"`

	// Maximum backup age that the purge process should observe.
	// +kubebuilder:default=0
	// +optional
	MaxBackupAge int `json:"maxBackupAge,omitempty"`

	// Maximum number of backups to keep (used by the purge process).
	// Default is unlimited.
	// +kubebuilder:default=0
	// +optional
	MaxBackupCount int `json:"maxBackupCount,omitempty"`

	// AWS Profile to use for authentication.
	// +optional
	ApiProfile string `json:"apiProfile,omitempty"`

	// Max upload bandwidth in MB/s.
	// Defaults to 50 MB/s.
	// +kubebuilder:default="50MB/s"
	// +optional
	TransferMaxBandwidth string `json:"transferMaxBandwidth,omitempty"`

	// Number of concurrent uploads.
	// Helps maximizing the speed of uploads but puts more pressure on the network.
	// Defaults to 0.
	// +kubebuilder:default=0
	// +optional
	ConcurrentTransfers int `json:"concurrentTransfers,omitempty"`

	// File size over which cloud specific cli tools are used for transfer.
	// Defaults to 100 MB.
	// +kubebuilder:default=104857600
	// +optional
	MultiPartUploadThreshold int `json:"multiPartUploadThreshold,omitempty"`

	// Chunk size in bytes for multipart uploads.
	// Leaving this empty uses medusa's default value
	// +optional
	MultiPartChunkSize int `json:"multiPartChunkSize,omitempty"`

	// Host to connect to for the storage backend.
	// +optional
	Host string `json:"host,omitempty"`

	// Region of the storage bucket.
	// Defaults to "default".
	// +optional
	Region string `json:"region,omitempty"`

	// Port to connect to for the storage backend.
	// +optional
	Port int `json:"port,omitempty"`

	// Whether to use SSL for the storage backend.
	// +optional
	Secure bool `json:"secure,omitempty"`

	// When using SSL, whether to also verify the certificate.
	// +optional
	SslVerify bool `json:"sslVerify,omitempty"`

	// Age after which orphan sstables can be deleted from the storage backend.
	// Protects from race conditions between purge and ongoing backups.
	// Defaults to 10 days.
	// +optional
	BackupGracePeriodInDays int `json:"backupGracePeriodInDays,omitempty"`

	// Pod storage settings for the local storage provider
	// +optional
	PodStorage *PodStorageSettings `json:"podStorage,omitempty"`
}

type Service struct {
	// GrpcPort to listen on when running as gRPC service
	// Included grpc in the field name to avoid misunderstanding with storage.port
	// +optional
	GrpcPort int `json:"grpcPort,omitempty"`

	// MetricsPort is the port of Medusa's Prometheus metrics endpoint. Defaults to 9500.
	// +kubebuilder:validation:Minimum=1025
	// +kubebuilder:validation:Maximum=65535
	// +optional
	MetricsPort int `json:"metricsPort,omitempty"`

	// MetricsTLS serves the metrics endpoint over mutual TLS, using the certificates from Encryption:
	// Medusa uses the server secret and the Vector agent the client secret. Requires Encryption.
	// Defaults to false (plain HTTP).
	// +optional
	MetricsTLS bool `json:"metricsTLS,omitempty"`

	// gRPC allows modifying the gRPC server settings in Medusa. Settings these values enables mTLS in the gRPC server.
	// +optional
	Encryption *GRPCEncryption `json:"encryption,omitempty"`
}

// DefaultGrpcPort is the port of Medusa's gRPC server when GrpcPort is unset.
const DefaultGrpcPort = 50051

// DefaultMetricsPort is the port of Medusa's Prometheus metrics endpoint when MetricsPort is unset.
// It is the value of Medusa's example config, and stays clear of node_exporter (9100), the
// management API metrics (9000) and MCAC (9103).
const DefaultMetricsPort = 9500

// MetricsPortOrDefault returns MetricsPort, or DefaultMetricsPort when it is unset.
func (s Service) MetricsPortOrDefault() int {
	if s.MetricsPort != 0 {
		return s.MetricsPort
	}
	return DefaultMetricsPort
}

// GrpcPortOrDefault returns GrpcPort, or DefaultGrpcPort when it is unset.
func (s Service) GrpcPortOrDefault() int {
	if s.GrpcPort != 0 {
		return s.GrpcPort
	}
	return DefaultGrpcPort
}

// MetricsTLSEnabled tells whether the metrics endpoint is served over mutual TLS: MetricsTLS is set and Encryption
// names both the server and the client secret. Every part of the TLS setup (medusa.ini, the Vector source and the
// client certificate volume) checks this, so they never disagree, even for an object the webhook did not validate.
func (s Service) MetricsTLSEnabled() bool {
	return s.MetricsTLS && s.Encryption != nil && s.Encryption.ServerSecretName != "" && s.Encryption.ClientSecretName != ""
}

type PodStorageSettings struct {
	// Settings for the pod's storage when backups use the local storage provider.

	// Storage class name to use for the pod's storage.
	StorageClassName string `json:"storageClassName,omitempty"`

	// Size of the pod's storage in bytes.
	// Defaults to 10 GB.
	// +kubebuilder:default="10Gi"
	// +optional
	Size resource.Quantity `json:"size,omitempty"`

	// Pod local storage access modes
	// +optional
	AccessModes []corev1.PersistentVolumeAccessMode `json:"accessModes,omitempty"`
}

type MedusaClusterTemplate struct {
	// MedusaConfigurationRef points to an existing MedusaConfiguration object.
	// The purpose is to allow shared default settings across several clusters.
	// StorageProperties override the settings from MedusaConfiguration object to allow customization.
	// +optional
	MedusaConfigurationRef corev1.ObjectReference `json:"medusaConfigurationRef,omitempty"`

	// MedusaContainerImage is the image characteristics to use for Medusa containers. Leave nil
	// to use a default image.
	// +optional
	ContainerImage *images.Image `json:"containerImage,omitempty"`

	// SecurityContext applied to the Medusa containers.
	// +optional
	SecurityContext *corev1.SecurityContext `json:"securityContext,omitempty"`

	// Defines the username and password that Medusa will use to authenticate CQL connections to Cassandra clusters.
	// These credentials will be automatically turned into CQL roles by cass-operator when bootstrapping the datacenter,
	// then passed to the Medusa instances, so that it can authenticate against nodes in the datacenter using CQL.
	// The secret must be in the same namespace as Cassandra and must contain two keys: "username" and "password".
	// +optional
	CassandraUserSecretRef corev1.LocalObjectReference `json:"cassandraUserSecretRef,omitempty"`

	// Provides all storage backend related properties for backups.
	StorageProperties Storage `json:"storageProperties,omitempty"`

	// Provides all service related properties for Medusa.
	ServiceProperties Service `json:"serviceProperties,omitempty"`

	// DEPRECATED: Please use ClientEncryptionStores instead.
	// Certificates for Medusa if client encryption is enabled in Cassandra.
	// The secret must be in the same namespace as Cassandra and must contain three keys: "rootca.crt", "client.crt_signed" and "client.key".
	// See https://docs.datastax.com/en/developer/python-driver/latest/security/ for more information on the required files.
	// +optional
	CertificatesSecretRef corev1.LocalObjectReference `json:"certificatesSecretRef,omitempty"`

	// Certificates for Medusa to use if Cassandra has client encryption enabled. Replaces CertificatesSecretRef.
	// The secret still must reside in the same namespace as the CassandraDatacenter, but we now allow configuring which keys contain which certificate component.
	// +optional
	ClientEncryptionStores *encryption.Stores `json:"clientEncryptionStores,omitempty"`

	// medusa-restore init container resources.
	// +optional
	InitContainerResources *corev1.ResourceRequirements `json:"initContainerResources,omitempty"`

	// Medusa main container resources.
	// +optional
	Resources *corev1.ResourceRequirements `json:"containerResources,omitempty"`

	// Define the readiness probe settings to use for the Medusa containers.
	// +optional
	ReadinessProbe *corev1.Probe `json:"readinessProbe,omitempty"`

	// Define the liveness probe settings to use for the Medusa containers.
	// +optional
	LivenessProbe *corev1.Probe `json:"livenessProbe,omitempty"`

	// PurgeBackups toggles if the medusa backups should be purged nightly or not
	// Defaults to true.
	// +kubebuilder:default=true
	// +optional
	PurgeBackups *bool `json:"purgeBackups,omitempty"`

	// Pitr configures Medusa commitlog archiving. Changing or removing this block rolls the Cassandra pods.
	// +optional
	Pitr *PitrConfig `json:"pitr,omitempty"`
}

// PitrConfig configures Medusa commitlog archiving for point-in-time recovery (PITR).
type PitrConfig struct {
	// Enabled turns on commitlog archiving and makes new backups eligible for PITR.
	// A restore target can replay archived commitlogs with archiving disabled.
	// When Vector is enabled, it scrapes Medusa's metrics for PITR-enabled datacenters.
	// +kubebuilder:default=false
	Enabled bool `json:"enabled"`

	// ArchiveIntervalSeconds is the time, in seconds, between commit log archive runs.
	// Must be at least 1. If unset, Medusa uses its own default (1 minute).
	// +kubebuilder:validation:Minimum=1
	// +optional
	ArchiveIntervalSeconds *int `json:"archiveIntervalSeconds,omitempty"`

	// SpoolDir is the directory where Medusa keeps commit logs before archiving them.
	// It must be on the same filesystem as the Cassandra commitlog directory.
	// Defaults to /var/lib/cassandra/commitlog_spool_dir.
	// +optional
	SpoolDir string `json:"spoolDir,omitempty"`
}

type GRPCEncryption struct {
	ClientSecretName string `json:"clientSecretName"`
	ServerSecretName string `json:"serverSecretName"`

	// ServerName is the DNS name that Medusa clients expect in the gRPC server certificate.
	// +kubebuilder:validation:MinLength=1
	ServerName string `json:"serverName"`
}
