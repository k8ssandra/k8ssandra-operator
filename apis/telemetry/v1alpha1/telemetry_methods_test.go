package v1alpha1

import (
	"testing"

	"github.com/stretchr/testify/assert"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"
)

func TestTelemetrySpec_IsPrometheusEnabled(t *testing.T) {
	tests := []struct {
		name string
		in   *TelemetrySpec
		want bool
	}{
		{
			name: "nil",
			in:   nil,
			want: false,
		},
		{
			name: "nil prometheus",
			in:   &TelemetrySpec{},
			want: false,
		},
		{
			name: "nil enabled",
			in: &TelemetrySpec{
				Prometheus: &PrometheusTelemetrySpec{},
			},
			want: false,
		},
		{
			name: "false",
			in: &TelemetrySpec{
				Prometheus: &PrometheusTelemetrySpec{
					Enabled: ptr.To(false),
				},
			},
			want: false,
		},
		{
			name: "true",
			in: &TelemetrySpec{
				Prometheus: &PrometheusTelemetrySpec{
					Enabled: ptr.To(true),
				},
			},
			want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.in.IsPrometheusEnabled())
		})
	}
}

func TestTelemetrySpec_IsMcacEnabled(t *testing.T) {
	tests := []struct {
		name string
		in   *TelemetrySpec
		want bool
	}{
		{
			name: "nil",
			in:   nil,
			want: false,
		},
		{
			name: "nil mcac",
			in:   &TelemetrySpec{},
			want: false,
		},
		{
			name: "nil enabled",
			in: &TelemetrySpec{
				Mcac: &McacTelemetrySpec{},
			},
			want: false,
		},
		{
			name: "false",
			in: &TelemetrySpec{
				Mcac: &McacTelemetrySpec{
					Enabled: ptr.To(false),
				},
			},
			want: false,
		},
		{
			name: "true",
			in: &TelemetrySpec{
				Mcac: &McacTelemetrySpec{
					Enabled: ptr.To(true),
				},
			},
			want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.in.IsMcacEnabled())
		})
	}
}

func TestTelemetrySpec_MergeWith(t *testing.T) {
	tests := []struct {
		name    string
		cluster *TelemetrySpec
		dc      *TelemetrySpec
		want    *TelemetrySpec
	}{
		{
			name:    "nil cluster, nil dc",
			cluster: nil,
			dc:      nil,
			want:    nil,
		},
		{
			name:    "empty cluster, empty dc",
			cluster: &TelemetrySpec{},
			dc:      &TelemetrySpec{},
			want:    &TelemetrySpec{},
		},
		{
			name: "non empty cluster, nil dc",
			cluster: &TelemetrySpec{
				Prometheus: &PrometheusTelemetrySpec{
					Enabled: ptr.To(true),
					CommonLabels: map[string]string{
						"key1": "value1",
					},
				},
			},
			dc: nil,
			want: &TelemetrySpec{
				Prometheus: &PrometheusTelemetrySpec{
					Enabled: ptr.To(true),
					CommonLabels: map[string]string{
						"key1": "value1",
					},
				},
			},
		},
		{
			name:    "nil cluster, non empty dc",
			cluster: nil,
			dc: &TelemetrySpec{
				Prometheus: &PrometheusTelemetrySpec{
					Enabled: ptr.To(true),
					CommonLabels: map[string]string{
						"key1": "value1",
					},
				},
			},
			want: &TelemetrySpec{
				Prometheus: &PrometheusTelemetrySpec{
					Enabled: ptr.To(true),
					CommonLabels: map[string]string{
						"key1": "value1",
					},
				},
			},
		},
		{
			name: "non empty cluster, non empty dc",
			cluster: &TelemetrySpec{
				Prometheus: &PrometheusTelemetrySpec{
					Enabled: ptr.To(true),
					CommonLabels: map[string]string{
						"key1": "cluster",
						"key2": "cluster",
					},
				},
			},
			dc: &TelemetrySpec{
				Prometheus: &PrometheusTelemetrySpec{
					Enabled: ptr.To(false),
					CommonLabels: map[string]string{
						"key1": "dc",
						"key3": "dc",
					},
				},
			},
			want: &TelemetrySpec{
				Prometheus: &PrometheusTelemetrySpec{
					Enabled: ptr.To(false),
					CommonLabels: map[string]string{
						"key1": "dc",
						"key2": "cluster",
						"key3": "dc",
					},
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.dc.MergeWith(tt.cluster))
		})
	}
}

// A set of tests for the trilean logic applied to the Enabled field, and the result of calling
// IsPrometheusEnabled on the merged object.
func TestTelemetrySpec_MergeEnabled(t *testing.T) {
	tests := []struct {
		name   string
		in     *TelemetrySpec
		parent *TelemetrySpec
		want   bool
	}{
		{
			name:   "receiver enabled nil, parent enabled nil",
			in:     &TelemetrySpec{Prometheus: &PrometheusTelemetrySpec{Enabled: nil}},
			parent: &TelemetrySpec{Prometheus: &PrometheusTelemetrySpec{Enabled: nil}},
			want:   false,
		},
		{
			name:   "receiver enabled nil, parent enabled false",
			in:     &TelemetrySpec{Prometheus: &PrometheusTelemetrySpec{Enabled: nil}},
			parent: &TelemetrySpec{Prometheus: &PrometheusTelemetrySpec{Enabled: ptr.To(false)}},
			want:   false,
		},
		{
			name:   "receiver enabled nil, parent enabled true",
			in:     &TelemetrySpec{Prometheus: &PrometheusTelemetrySpec{Enabled: nil}},
			parent: &TelemetrySpec{Prometheus: &PrometheusTelemetrySpec{Enabled: ptr.To(true)}},
			want:   true,
		},
		{
			name:   "receiver enabled false, parent enabled nil",
			in:     &TelemetrySpec{Prometheus: &PrometheusTelemetrySpec{Enabled: ptr.To(false)}},
			parent: &TelemetrySpec{Prometheus: &PrometheusTelemetrySpec{Enabled: nil}},
			want:   false,
		},
		{
			name:   "receiver enabled false, parent enabled false",
			in:     &TelemetrySpec{Prometheus: &PrometheusTelemetrySpec{Enabled: ptr.To(false)}},
			parent: &TelemetrySpec{Prometheus: &PrometheusTelemetrySpec{Enabled: ptr.To(false)}},
			want:   false,
		},
		{
			name:   "receiver enabled false, parent enabled true",
			in:     &TelemetrySpec{Prometheus: &PrometheusTelemetrySpec{Enabled: ptr.To(false)}},
			parent: &TelemetrySpec{Prometheus: &PrometheusTelemetrySpec{Enabled: ptr.To(true)}},
			want:   false,
		},
		{
			name:   "receiver enabled true, parent enabled nil",
			in:     &TelemetrySpec{Prometheus: &PrometheusTelemetrySpec{Enabled: ptr.To(true)}},
			parent: &TelemetrySpec{Prometheus: &PrometheusTelemetrySpec{Enabled: nil}},
			want:   true,
		},
		{
			name:   "receiver enabled true, parent enabled false",
			in:     &TelemetrySpec{Prometheus: &PrometheusTelemetrySpec{Enabled: ptr.To(true)}},
			parent: &TelemetrySpec{Prometheus: &PrometheusTelemetrySpec{Enabled: ptr.To(false)}},
			want:   true,
		},
		{
			name:   "receiver enabled true, parent enabled true",
			in:     &TelemetrySpec{Prometheus: &PrometheusTelemetrySpec{Enabled: ptr.To(true)}},
			parent: &TelemetrySpec{Prometheus: &PrometheusTelemetrySpec{Enabled: ptr.To(true)}},
			want:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.in.MergeWith(tt.parent).IsPrometheusEnabled())
		})
	}
}

func TestTelemetrySpec_MergeVectorEnv(t *testing.T) {
	cluster := &TelemetrySpec{Vector: &VectorSpec{Env: []corev1.EnvVar{
		{Name: "OPENSSL_CONF", Value: "/cluster.cnf"},
		{Name: "CLUSTER_ONLY", Value: "c"},
	}}}
	dc := &TelemetrySpec{Vector: &VectorSpec{Env: []corev1.EnvVar{
		{Name: "OPENSSL_CONF", Value: "/dc.cnf"},
		{Name: "DC_ONLY", Value: "d"},
	}}}

	merged := dc.MergeWith(cluster)

	assert.ElementsMatch(t, []corev1.EnvVar{
		{Name: "OPENSSL_CONF", Value: "/dc.cnf"},
		{Name: "CLUSTER_ONLY", Value: "c"},
		{Name: "DC_ONLY", Value: "d"},
	}, merged.Vector.Env)
}
