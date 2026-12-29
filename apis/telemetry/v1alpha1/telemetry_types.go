// Package v1alpha1: Types in this package are instantiated in the other types in k8ssandra-operator, especially Cassandra types.
// +kubebuilder:object:generate=true
package v1alpha1

import (
	promapi "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type TelemetrySpec struct {
	Prometheus *PrometheusTelemetrySpec `json:"prometheus,omitempty"`
	Mcac       *McacTelemetrySpec       `json:"mcac,omitempty"`
	Vector     *VectorSpec              `json:"vector,omitempty"`
	Cassandra  *CassandraAgentSpec      `json:"cassandra,omitempty"`
}

type PrometheusTelemetrySpec struct {
	// Enable the creation of Prometheus serviceMonitors for this resource (Cassandra).
	Enabled *bool `json:"enabled,omitempty"`
	// CommonLabels are applied to all serviceMonitors created.
	// +optional
	CommonLabels map[string]string `json:"commonLabels,omitempty"`
}

type VectorSpec struct {
	// Enabled enables the Vector agent for this resource (Cassandra or Reaper).
	// Enabling the vector agent will inject a sidecar container into the pod.
	Enabled *bool `json:"enabled,omitempty"`

	// Resources is the resource requirements for the Vector agent.
	Resources *corev1.ResourceRequirements `json:"resources,omitempty"`

	// Image is the name of the Vector image to use. If not set, the default image will be used.
	// +optional
	Image string `json:"image,omitempty"`

	// ScrapeInterval is the interval at which the Vector agent will scrape the metrics endpoint.
	// Use values like 30s, 1m, 5m.
	// +optional
	// kube:default=30s
	ScrapeInterval *metav1.Duration `json:"scrapeInterval,omitempty"`

	// Config is raw TOML merged into the generated Vector configuration.
	// This can be used to set global Vector options or anything that does not fit the components model.
	// +optional
	Config string `json:"config,omitempty"`

	Components *VectorComponentsSpec `json:"components,omitempty"`

	// Env is a list of environment variables to set in the Vector agent container: server-system-logger
	// in the Cassandra pods and reaper-vector-agent in the Reaper pod. They are merged with the variables
	// already set on the container, and replace any variable with the same name. In the Cassandra pods,
	// POD_NAME, NODE_NAME, CLUSTER_NAME, DATACENTER_NAME, RACK_NAME and NAMESPACE are ignored, since the
	// generated Vector configuration relies on the values cass-operator sets for them.
	// For example, OPENSSL_CONF can point Vector to an OpenSSL configuration that only allows TLS 1.3.
	// +optional
	Env []corev1.EnvVar `json:"env,omitempty"`
}

type VectorComponentsSpec struct {
	// Sources is the list of sources to use for the Vector agent.
	// +optional
	Sources []VectorSourceSpec `json:"sources,omitempty"`

	// Sinks is the list of sinks to use for the Vector agent.
	// +optional
	Sinks []VectorSinkSpec `json:"sinks,omitempty"`

	// Transforms is the list of transforms to use for the Vector agent.
	// +optional
	Transforms []VectorTransformSpec `json:"transforms,omitempty"`
}

type VectorSourceSpec struct {
	// Name is the name of the source.
	Name string `json:"name"`

	// Type is the type of the source.
	Type string `json:"type"`

	// Config is the configuration for the source.
	// +optional
	Config string `json:"config,omitempty"`
}

type VectorSinkSpec struct {
	// Name is the name of the sink.
	Name string `json:"name"`

	// Type is the type of the sink.
	Type string `json:"type"`

	// Inputs is the list of inputs for the transform.
	// +optional
	Inputs []string `json:"inputs,omitempty"`

	// Config is the configuration for the sink.
	// +optional
	Config string `json:"config,omitempty"`
}

type VectorTransformSpec struct {
	// Name is the name of the transform.
	Name string `json:"name"`

	// Type is the type of the transform.
	Type string `json:"type"`

	// Inputs is the list of inputs for the transform.
	// +optional
	Inputs []string `json:"inputs,omitempty"`

	// Config is the configuration for the transform.
	// +optional
	Config string `json:"config,omitempty"`
}

// DEPRECATED MCAC has been deprecated in favor of the new metrics endpoint
type McacTelemetrySpec struct {
	// MetricFilters allows passing filters to MCAC in order to reduce the amount of extracted metrics.
	// Not setting this field will result in the default filters being used:
	// - "deny:org.apache.cassandra.metrics.Table"
	// - "deny:org.apache.cassandra.metrics.table"
	// - "allow:org.apache.cassandra.metrics.table.live_ss_table_count"
	// - "allow:org.apache.cassandra.metrics.Table.LiveSSTableCount"
	// - "allow:org.apache.cassandra.metrics.table.live_disk_space_used"
	// - "allow:org.apache.cassandra.metrics.table.LiveDiskSpaceUsed"
	// - "allow:org.apache.cassandra.metrics.Table.Pending"
	// - "allow:org.apache.cassandra.metrics.Table.Memtable"
	// - "allow:org.apache.cassandra.metrics.Table.Compaction"
	// - "allow:org.apache.cassandra.metrics.table.read"
	// - "allow:org.apache.cassandra.metrics.table.write"
	// - "allow:org.apache.cassandra.metrics.table.range"
	// - "allow:org.apache.cassandra.metrics.table.coordinator"
	// - "allow:org.apache.cassandra.metrics.table.dropped_mutations"
	// Setting it to an empty list will result in all metrics being extracted.
	// +optional
	MetricFilters *[]string `json:"metricFilters,omitempty"`

	// enabled sets whether MCAC (legacy metrics endpoint) is enabled.
	// This is considered false by default.
	Enabled *bool `json:"enabled,omitempty"`
}

type CassandraAgentSpec struct {
	Endpoint *Endpoint               `json:"endpoint,omitempty"`
	Relabels []promapi.RelabelConfig `json:"relabels,omitempty"`
}

type Endpoint struct {
	Address string     `json:"address,omitempty"`
	Port    string     `json:"port,omitempty"`
	TLS     *TLSConfig `json:"tls,omitempty"`
}

type TLSConfig struct {
	CAFile   string `json:"ca.crt,omitempty"`
	CertFile string `json:"tls.crt,omitempty"`
	KeyFile  string `json:"tls.key,omitempty"`
}
