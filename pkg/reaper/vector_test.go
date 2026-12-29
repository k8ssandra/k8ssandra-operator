package reaper

import (
	"testing"

	corev1 "k8s.io/api/core/v1"

	testlogr "github.com/go-logr/logr/testing"
	cassdcapi "github.com/k8ssandra/cass-operator/apis/cassandra/v1beta1"
	api "github.com/k8ssandra/k8ssandra-operator/apis/reaper/v1alpha1"
	telemetryapi "github.com/k8ssandra/k8ssandra-operator/apis/telemetry/v1alpha1"
	"github.com/k8ssandra/k8ssandra-operator/pkg/telemetry"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/utils/ptr"
)

func TestConfigureVector(t *testing.T) {
	telemetrySpec := &telemetryapi.TelemetrySpec{Vector: &telemetryapi.VectorSpec{Enabled: ptr.To(true)}}
	reaper := &api.Reaper{}
	reaper.Spec.Telemetry = telemetrySpec

	template := &corev1.PodTemplateSpec{}
	fakeDc := &cassdcapi.CassandraDatacenter{}

	logger := testlogr.NewTestLogger(t)
	configureVector(reaper, template, fakeDc, logger, getTestImageRegistry(t))

	assert.Equal(t, 1, len(template.Spec.Containers))
	assert.Equal(t, "reaper-vector-agent", template.Spec.Containers[0].Name)
	assert.Equal(t, resource.MustParse(telemetry.DefaultVectorCpuLimit), *template.Spec.Containers[0].Resources.Limits.Cpu())
	assert.Equal(t, resource.MustParse(telemetry.DefaultVectorCpuRequest), *template.Spec.Containers[0].Resources.Requests.Cpu())
	assert.Equal(t, resource.MustParse(telemetry.DefaultVectorMemoryLimit), *template.Spec.Containers[0].Resources.Limits.Memory())
	assert.Equal(t, resource.MustParse(telemetry.DefaultVectorMemoryRequest), *template.Spec.Containers[0].Resources.Requests.Memory())

	// Verify security context settings
	var vectorContainer *corev1.Container
	for i := range template.Spec.Containers {
		if template.Spec.Containers[i].Name == "reaper-vector-agent" {
			vectorContainer = &template.Spec.Containers[i]
			break
		}
	}
	require.NotNil(t, vectorContainer, "vector container not found")
	securityContext := vectorContainer.SecurityContext
	require.NotNil(t, securityContext)
	assert.True(t, *securityContext.RunAsNonRoot)
	assert.Equal(t, int64(1000), *securityContext.RunAsUser)
	assert.True(t, *securityContext.ReadOnlyRootFilesystem)
	assert.False(t, *securityContext.AllowPrivilegeEscalation)
	assert.Equal(t, []corev1.Capability{"ALL"}, securityContext.Capabilities.Drop)
}

func TestConfigureVectorEnv(t *testing.T) {
	reaper := &api.Reaper{}
	reaper.Spec.Telemetry = &telemetryapi.TelemetrySpec{Vector: &telemetryapi.VectorSpec{
		Enabled: ptr.To(true),
		Env: []corev1.EnvVar{
			{Name: "OPENSSL_CONF", Value: "/etc/ssl/tls13.cnf"},
			{Name: "VECTOR_LOG", Value: "debug"},
		},
	}}

	template := &corev1.PodTemplateSpec{}
	configureVector(reaper, template, &cassdcapi.CassandraDatacenter{}, testlogr.NewTestLogger(t), getTestImageRegistry(t))

	require.Len(t, template.Spec.Containers, 1)
	assert.Equal(t, []corev1.EnvVar{
		{Name: "OPENSSL_CONF", Value: "/etc/ssl/tls13.cnf"},
		{Name: "VECTOR_LOG", Value: "debug"},
	}, template.Spec.Containers[0].Env)
}

func TestConfigureVectorKeepsExistingContainerFields(t *testing.T) {
	reaper := &api.Reaper{}
	reaper.Spec.Telemetry = &telemetryapi.TelemetrySpec{Vector: &telemetryapi.VectorSpec{
		Enabled: ptr.To(true),
		Image:   "example/vector:custom",
		Env:     []corev1.EnvVar{{Name: "VECTOR_LOG", Value: "debug"}},
	}}

	securityContext := &corev1.SecurityContext{RunAsUser: ptr.To[int64](2000)}
	template := &corev1.PodTemplateSpec{Spec: corev1.PodSpec{Containers: []corev1.Container{
		{Name: "reaper"},
		{
			Name:            VectorContainerName,
			Image:           "example/vector:old",
			ImagePullPolicy: corev1.PullAlways,
			SecurityContext: securityContext,
			Args:            []string{"--verbose"},
			Env: []corev1.EnvVar{
				{Name: "EXISTING", Value: "kept"},
				{Name: "VECTOR_LOG", Value: "info"},
			},
			VolumeMounts: []corev1.VolumeMount{{Name: "extra", MountPath: "/extra"}},
		},
	}}}

	configureVector(reaper, template, &cassdcapi.CassandraDatacenter{}, testlogr.NewTestLogger(t), getTestImageRegistry(t))

	require.Len(t, template.Spec.Containers, 2)
	vectorContainer := template.Spec.Containers[1]
	assert.Equal(t, VectorContainerName, vectorContainer.Name)
	assert.Equal(t, "example/vector:custom", vectorContainer.Image)
	assert.Equal(t, corev1.PullAlways, vectorContainer.ImagePullPolicy)
	assert.Equal(t, securityContext, vectorContainer.SecurityContext)
	assert.Equal(t, []string{"--verbose"}, vectorContainer.Args)
	assert.Equal(t, []corev1.EnvVar{
		{Name: "EXISTING", Value: "kept"},
		{Name: "VECTOR_LOG", Value: "debug"},
	}, vectorContainer.Env)
	assert.Equal(t, []corev1.VolumeMount{
		{Name: "extra", MountPath: "/extra"},
		{Name: "reaper-vector-config", MountPath: "/etc/vector"},
	}, vectorContainer.VolumeMounts)
	assert.Equal(t, resource.MustParse(telemetry.DefaultVectorCpuLimit), *vectorContainer.Resources.Limits.Cpu())
}

func TestVectorEnvInReaperWorkloads(t *testing.T) {
	vectorSpec := &telemetryapi.VectorSpec{
		Enabled: ptr.To(true),
		Env:     []corev1.EnvVar{{Name: "OPENSSL_CONF", Value: "/etc/ssl/tls13.cnf"}},
	}
	logger := testlogr.NewTestLogger(t)

	t.Run("Deployment", func(t *testing.T) {
		reaper := newTestReaper()
		reaper.Spec.Telemetry = &telemetryapi.TelemetrySpec{Vector: vectorSpec}
		deployment := NewDeployment(reaper, newTestDatacenter(), nil, nil, logger, getTestImageRegistry(t))
		assertVectorEnv(t, deployment.Spec.Template)
	})

	t.Run("StatefulSet", func(t *testing.T) {
		reaper := newTestControlPlaneReaper()
		reaper.Spec.Telemetry = &telemetryapi.TelemetrySpec{Vector: vectorSpec}
		sts := NewStatefulSet(reaper, newTestDatacenter(), logger, getTestImageRegistry(t))
		assertVectorEnv(t, sts.Spec.Template)
	})
}

func assertVectorEnv(t *testing.T, template corev1.PodTemplateSpec) {
	t.Helper()
	var vectorContainer, reaperContainer *corev1.Container
	for i := range template.Spec.Containers {
		switch template.Spec.Containers[i].Name {
		case VectorContainerName:
			vectorContainer = &template.Spec.Containers[i]
		case "reaper":
			reaperContainer = &template.Spec.Containers[i]
		}
	}
	require.NotNil(t, vectorContainer)
	require.NotNil(t, reaperContainer)
	assert.Equal(t, []corev1.EnvVar{{Name: "OPENSSL_CONF", Value: "/etc/ssl/tls13.cnf"}}, vectorContainer.Env)
	for _, envVar := range reaperContainer.Env {
		assert.NotEqual(t, "OPENSSL_CONF", envVar.Name, "Vector env must not leak into the Reaper container")
	}
}
