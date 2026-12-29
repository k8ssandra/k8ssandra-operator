// Some of the tests in this package target functions from pkg/telemetryapi, because they need to be envtests. We prefer to keep envtests in the controller
// packages.
package k8ssandra

import (
	"context"

	"testing"

	testlogr "github.com/go-logr/logr/testing"
	cassdcapi "github.com/k8ssandra/cass-operator/apis/cassandra/v1beta1"
	k8ssandraapi "github.com/k8ssandra/k8ssandra-operator/apis/k8ssandra/v1alpha1"
	telemetryapi "github.com/k8ssandra/k8ssandra-operator/apis/telemetry/v1alpha1"
	"github.com/k8ssandra/k8ssandra-operator/pkg/config"
	"github.com/k8ssandra/k8ssandra-operator/pkg/telemetry"
	"github.com/k8ssandra/k8ssandra-operator/pkg/test"
	promapi "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// new_DummyK8ssandraClusterReconciler gives us back a `K8ssandraClusterReconciler` with just the fields that we need to test `reconcileCassandraDCTelemetry()`.
func newDummyK8ssandraClusterReconciler() K8ssandraClusterReconciler {
	return K8ssandraClusterReconciler{ReconcilerConfig: &config.ReconcilerConfig{DefaultDelay: interval}}
}

// Test_reconcileCassandraDCTelemetry_TracksNamespaces tests that the servicemonitor is created in the namespace of the CassandraDC,
// not the namespace of the k8ssandraCluster.
func Test_reconcileCassandraDCTelemetry_TracksNamespaces(t *testing.T) {
	// Test fixtures
	r := newDummyK8ssandraClusterReconciler()
	ctx := context.Background()
	fakeClient := test.NewFakeClientWRestMapper()
	testLogger := testlogr.NewTestLogger(t)
	// Resources to create
	cfg := telemetry.PrometheusResourcer{
		MonitoringTargetNS:   "test-namespace",
		MonitoringTargetName: "test-dc-name",
		Logger:               testLogger,
		CommonLabels:         map[string]string{k8ssandraapi.K8ssandraClusterNameLabel: "test-cluster-name"},
		ServiceMonitorName:   "test-cluster-name" + "-" + "test-dc-name" + "-" + "cass-servicemonitor",
	}
	cassDC := test.NewCassandraDatacenter(cfg.MonitoringTargetName, cfg.MonitoringTargetNS)
	kc := test.NewK8ssandraCluster("test-cluster-name", "test-kc-namespace")
	kc.Spec.Cassandra.Datacenters = []k8ssandraapi.CassandraDatacenterTemplate{
		{
			Meta: k8ssandraapi.EmbeddedObjectMeta{
				Namespace: cassDC.Namespace,
				Name:      cassDC.Name,
			},
			DatacenterOptions: k8ssandraapi.DatacenterOptions{
				Telemetry: &telemetryapi.TelemetrySpec{
					Prometheus: &telemetryapi.PrometheusTelemetrySpec{
						Enabled:      ptr.To(true),
						CommonLabels: map[string]string{"test-label": "test"},
					},
				},
			},
		},
	}
	if recResult := r.reconcileCassandraDCTelemetry(ctx, &kc, kc.Spec.Cassandra.Datacenters[0], &cassDC, testLogger, fakeClient); recResult.Completed() {
		_, err := recResult.Output()
		if err != nil {
			assert.Fail(t, "reconciliation failed", err)
		}
	}
	currentSM := &promapi.ServiceMonitor{}
	if err := fakeClient.Get(ctx, types.NamespacedName{Name: cfg.ServiceMonitorName, Namespace: cfg.MonitoringTargetNS}, currentSM); err != nil {
		assert.Fail(t, "could not get actual ServiceMonitor after reconciling k8ssandra cluster", err)
	}
	assert.NotEmpty(t, currentSM.Spec.Endpoints)
	assert.NotEqual(t, kc.Namespace, currentSM.Namespace)
	assert.Contains(t, currentSM.Labels, "test-label")
}

// cass-operator labels the Services with the Cassandra cluster name, which differs
// from the K8ssandraCluster name when spec.cassandra.clusterName is set. With the
// wrong name the ServiceMonitor finds no Service.
func Test_reconcileCassandraDCTelemetry_SelectsCassandraClusterName(t *testing.T) {
	r := newDummyK8ssandraClusterReconciler()
	ctx := context.Background()
	fakeClient := test.NewFakeClientWRestMapper()
	cassDC := test.NewCassandraDatacenter("test-dc-name", "test-namespace")
	kc := test.NewK8ssandraCluster("test-cluster-name", "test-kc-namespace")
	kc.Spec.Cassandra.ClusterName = "Custom Cluster"
	dcTemplate := k8ssandraapi.CassandraDatacenterTemplate{
		DatacenterOptions: k8ssandraapi.DatacenterOptions{
			Telemetry: &telemetryapi.TelemetrySpec{
				Prometheus: &telemetryapi.PrometheusTelemetrySpec{Enabled: ptr.To(true)},
			},
		},
	}
	result := r.reconcileCassandraDCTelemetry(ctx, &kc, dcTemplate, &cassDC, testlogr.NewTestLogger(t), fakeClient)
	require.False(t, result.Completed(), "reconciliation failed")

	serviceMonitors := &promapi.ServiceMonitorList{}
	require.NoError(t, fakeClient.List(ctx, serviceMonitors))
	require.Len(t, serviceMonitors.Items, 1)
	assert.Contains(t, serviceMonitors.Items[0].Spec.Selector.MatchExpressions, metav1.LabelSelectorRequirement{
		Key:      cassdcapi.ClusterLabel,
		Operator: metav1.LabelSelectorOpIn,
		Values:   []string{cassdcapi.CleanLabelValue("Custom Cluster")},
	})
}

func Test_mergeTelemetrySpecs(t *testing.T) {
	cassDC := test.NewCassandraDatacenter("test-dc", "test-namespace")
	kc := test.NewK8ssandraCluster("test-cluster-name", "test-kc-namespace")

	kc.Spec.Cassandra.Telemetry = &telemetryapi.TelemetrySpec{
		Mcac: &telemetryapi.McacTelemetrySpec{
			Enabled: ptr.To(true),
		},
	}

	kc.Spec.Cassandra.Datacenters = []k8ssandraapi.CassandraDatacenterTemplate{
		{
			Meta: k8ssandraapi.EmbeddedObjectMeta{
				Namespace: cassDC.Namespace,
				Name:      cassDC.Name,
			},
			DatacenterOptions: k8ssandraapi.DatacenterOptions{
				Telemetry: &telemetryapi.TelemetrySpec{
					Prometheus: &telemetryapi.PrometheusTelemetrySpec{
						Enabled:      ptr.To(true),
						CommonLabels: map[string]string{"test-label": "test"},
					},
					Mcac: &telemetryapi.McacTelemetrySpec{
						Enabled: ptr.To(false),
					},
				},
			},
		},
	}

	// This test probably shouldn't be here anymore, but help with PR review, I'll keep it here for now
	merged := kc.Spec.Cassandra.Datacenters[0].MergeTelemetry(kc.Spec.Cassandra)
	assert.NotNil(t, merged)
	assert.False(t, *merged.Mcac.Enabled)
	assert.True(t, *merged.Prometheus.Enabled)
}
