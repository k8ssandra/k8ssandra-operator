package k8ssandra

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/go-logr/logr"

	"github.com/k8ssandra/k8ssandra-operator/pkg/medusa"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	cassdcapi "github.com/k8ssandra/cass-operator/apis/cassandra/v1beta1"
	api "github.com/k8ssandra/k8ssandra-operator/apis/k8ssandra/v1alpha1"
	medusaapi "github.com/k8ssandra/k8ssandra-operator/apis/medusa/v1alpha1"
	cassandra "github.com/k8ssandra/k8ssandra-operator/pkg/cassandra"
	"github.com/k8ssandra/k8ssandra-operator/pkg/config"
	"github.com/k8ssandra/k8ssandra-operator/pkg/images"
	k8ssandrameta "github.com/k8ssandra/k8ssandra-operator/pkg/meta"
	"github.com/k8ssandra/k8ssandra-operator/pkg/utils"
	"github.com/k8ssandra/k8ssandra-operator/test/framework"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"

	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

const (
	medusaImageRepo                     = "test"
	cassandraUserSecret                 = "medusa-secret"
	k8ssandraClusterName                = "test"
	medusaConfigName                    = "medusa-config"
	medusaBucketSecretName              = "medusa-bucket-secret"
	prefixFromMedusaConfig              = "prefix-from-medusa-config"
	prefixFromClusterSpec               = "prefix-from-cluster-spec"
	defaultConcurrentTransfers          = 1
	concurrentTransfersFromMedusaConfig = 2
	keyFilePresent                      = true
	keyFileAbsent                       = false
)

func dcTemplate(dcName string, dataPlaneContext string) api.CassandraDatacenterTemplate {
	return api.CassandraDatacenterTemplate{
		Meta: api.EmbeddedObjectMeta{
			Name: dcName,
		},
		K8sContext: dataPlaneContext,
		Size:       3,
		DatacenterOptions: api.DatacenterOptions{
			ServerVersion: "3.11.14",
			StorageConfig: &cassdcapi.StorageConfig{
				CassandraDataVolumeClaimSpec: &corev1.PersistentVolumeClaimSpec{
					StorageClassName: &defaultStorageClass,
				},
			},
		},
	}
}

func MedusaConfig(name, namespace string) *medusaapi.MedusaConfiguration {
	return &medusaapi.MedusaConfiguration{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
		},
		Spec: medusaapi.MedusaConfigurationSpec{
			StorageProperties: medusaapi.Storage{
				StorageProvider:     "s3_compatible",
				BucketName:          "not-real",
				Prefix:              prefixFromMedusaConfig,
				ConcurrentTransfers: concurrentTransfersFromMedusaConfig,
			},
		},
	}
}

func medusaTemplateWithoutConfigRef() *medusaapi.MedusaClusterTemplate {
	return medusaTemplate(nil)
}

func medusaTemplateWithConfigRef(configRefName string) *medusaapi.MedusaClusterTemplate {
	configRef := &corev1.ObjectReference{
		Name: configRefName,
	}
	return medusaTemplate(configRef)
}

func medusaTemplateWithConfigRefWithoutPrefix(configRefName string) *medusaapi.MedusaClusterTemplate {
	template := medusaTemplateWithConfigRef(configRefName)
	template.StorageProperties.Prefix = ""
	return template
}

func medusaTemplateWithConfigRefWithPrefix(configRefName, prefix string) *medusaapi.MedusaClusterTemplate {
	template := medusaTemplateWithConfigRef(configRefName)
	template.StorageProperties.Prefix = prefix
	return template
}

func medusaTemplate(configObjectReference *corev1.ObjectReference) *medusaapi.MedusaClusterTemplate {
	template := medusaapi.MedusaClusterTemplate{
		ContainerImage: &images.Image{
			Repository: medusaImageRepo,
		},
		PurgeBackups: ptr.To(true),
		StorageProperties: medusaapi.Storage{
			StorageProvider: "s3_compatible",
			BucketName:      "not-real",
			StorageSecretRef: corev1.LocalObjectReference{
				Name: cassandraUserSecret,
			},
		},
		CassandraUserSecretRef: corev1.LocalObjectReference{
			Name: cassandraUserSecret,
		},
		ReadinessProbe: &corev1.Probe{
			InitialDelaySeconds: 1,
			TimeoutSeconds:      2,
			PeriodSeconds:       3,
			SuccessThreshold:    1,
			FailureThreshold:    5,
		},
		LivenessProbe: &corev1.Probe{
			InitialDelaySeconds: 6,
			TimeoutSeconds:      7,
			PeriodSeconds:       8,
			SuccessThreshold:    1,
			FailureThreshold:    10,
		},
		Resources: &corev1.ResourceRequirements{
			Limits: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("500m"),
				corev1.ResourceMemory: resource.MustParse("1Gi"),
			},
			Requests: corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("150m"),
				corev1.ResourceMemory: resource.MustParse("500Mi"),
			},
		},
	}

	if configObjectReference != nil {
		configObjectReference.DeepCopyInto(&template.MedusaConfigurationRef)
		// User should not specify both storage secret reference and medusaconfigurationref
		template.StorageProperties.StorageSecretRef.Name = ""
	}

	return &template
}

func createMultiDcClusterWithMedusa(t *testing.T, ctx context.Context, f *framework.Framework, namespace string) {
	require := require.New(t)

	kc := &api.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace,
			Name:      k8ssandraClusterName,
		},
		Spec: api.K8ssandraClusterSpec{
			Cassandra: &api.CassandraClusterTemplate{
				DatacenterOptions: api.DatacenterOptions{
					ServerVersion: "3.11.14",
				},
				Datacenters: []api.CassandraDatacenterTemplate{
					dcTemplate("dc1", f.DataPlaneContexts[0]),
					dcTemplate("dc2", f.DataPlaneContexts[1]),
				},
			},
			Medusa: medusaTemplateWithoutConfigRef(),
		},
	}
	require.NotNil(kc.Spec.Medusa.MedusaConfigurationRef)
	require.Equal("", kc.Spec.Medusa.MedusaConfigurationRef.Name)
	require.Equal("", kc.Spec.Medusa.MedusaConfigurationRef.Namespace)

	t.Log("Creating k8ssandracluster with Medusa")
	err := f.Client.Create(ctx, kc)
	require.NoError(err, "failed to create K8ssandraCluster")
	verifyReplicatedSecretReconciled(ctx, t, f, kc)

	t.Log("check that dc1 was created")
	dc1Key := framework.ClusterKey{NamespacedName: types.NamespacedName{Namespace: namespace, Name: "dc1"}, K8sContext: f.DataPlaneContexts[0]}
	require.Eventually(f.DatacenterExists(ctx, dc1Key), timeout, interval)

	t.Log("verify the config map exists and has the contents from the MedusaConfiguration object")
	defaultPrefix := kc.Spec.Medusa.StorageProperties.Prefix
	verifyConfigMap(require, ctx, f, namespace, defaultPrefix, defaultConcurrentTransfers, keyFilePresent)

	t.Log("update datacenter status to scaling up")
	err = f.PatchDatacenterStatus(ctx, dc1Key, func(dc *cassdcapi.CassandraDatacenter) {
		dc.SetCondition(cassdcapi.DatacenterCondition{
			Type:               cassdcapi.DatacenterScalingUp,
			Status:             corev1.ConditionTrue,
			LastTransitionTime: metav1.Now(),
		})
	})
	require.NoError(err, "failed to patch datacenter status")

	kcKey := framework.ClusterKey{K8sContext: f.ControlPlaneContext, NamespacedName: types.NamespacedName{Namespace: namespace, Name: k8ssandraClusterName}}

	t.Log("check that the K8ssandraCluster status is updated")
	require.Eventually(func() bool {
		kc := &api.K8ssandraCluster{}
		err = f.Get(ctx, kcKey, kc)

		if err != nil {
			t.Logf("failed to get K8ssandraCluster: %v", err)
			return false
		}

		if len(kc.Status.Datacenters) == 0 {
			return false
		}

		k8ssandraStatus, found := kc.Status.Datacenters[dc1Key.Name]
		if !found {
			t.Logf("status for datacenter %s not found", dc1Key)
			return false
		}

		condition := FindDatacenterCondition(k8ssandraStatus.Cassandra, cassdcapi.DatacenterScalingUp)
		return condition != nil || condition.Status != corev1.ConditionFalse
	}, timeout, interval, "timed out waiting for K8ssandraCluster status update")

	dc1 := &cassdcapi.CassandraDatacenter{}
	err = f.Get(ctx, dc1Key, dc1)
	checkMedusaObjectsCompliance(t, f, dc1, kc)

	t.Log("check that dc2 has not been created yet")
	dc2Key := framework.ClusterKey{NamespacedName: types.NamespacedName{Namespace: namespace, Name: "dc2"}, K8sContext: f.DataPlaneContexts[1]}
	dc2 := &cassdcapi.CassandraDatacenter{}
	err = f.Get(ctx, dc2Key, dc2)
	require.True(err != nil && errors.IsNotFound(err), "dc2 should not be created until dc1 is ready")

	t.Log("update dc1 status to ready")
	err = f.PatchDatacenterStatus(ctx, dc1Key, func(dc *cassdcapi.CassandraDatacenter) {
		dc.Status.CassandraOperatorProgress = cassdcapi.ProgressReady
		dc.SetCondition(cassdcapi.DatacenterCondition{
			Type:               cassdcapi.DatacenterReady,
			Status:             corev1.ConditionTrue,
			LastTransitionTime: metav1.Now(),
		})
	})
	require.NoError(err, "failed to update dc1 status to ready")
	checkPurgeSchedule(t, ctx, namespace, kc, dc1, f, f.DataPlaneContexts[0])

	require.Eventually(func() bool {
		return f.UpdateDatacenterGeneration(ctx, t, dc1Key)
	}, timeout, interval, "failed to update dc1 generation")

	t.Log("check that dc2 was created")
	require.Eventually(f.DatacenterExists(ctx, dc2Key), timeout, interval)

	t.Log("check that remote seeds are set on dc2")
	dc2 = &cassdcapi.CassandraDatacenter{}
	err = f.Get(ctx, dc2Key, dc2)
	require.NoError(err, "failed to get dc2")

	t.Log("update dc2 status to ready")
	err = f.PatchDatacenterStatus(ctx, dc2Key, func(dc *cassdcapi.CassandraDatacenter) {
		dc.Status.CassandraOperatorProgress = cassdcapi.ProgressReady
		dc.SetCondition(cassdcapi.DatacenterCondition{
			Type:               cassdcapi.DatacenterReady,
			Status:             corev1.ConditionTrue,
			LastTransitionTime: metav1.Now(),
		})
	})
	require.NoError(err, "failed to update dc2 status to ready")

	require.Eventually(func() bool {
		return f.UpdateDatacenterGeneration(ctx, t, dc2Key)
	}, timeout, interval, "failed to update dc2 generation")

	t.Log("check that dc2 was rebuilt")
	verifyRebuildTaskCreated(ctx, t, f, dc2Key, dc1Key, kc)
	rebuildTaskKey := framework.NewClusterKey(f.DataPlaneContexts[1], kc.Namespace, "dc2-rebuild")
	setRebuildTaskFinished(ctx, t, f, rebuildTaskKey, dc2Key)

	checkMedusaObjectsCompliance(t, f, dc2, kc)
	checkPurgeSchedule(t, ctx, namespace, kc, dc2, f, f.DataPlaneContexts[1])

	t.Log("check that the K8ssandraCluster status is updated")
	require.Eventually(func() bool {
		kc := &api.K8ssandraCluster{}
		err = f.Get(ctx, kcKey, kc)
		if err != nil {
			t.Logf("failed to get K8ssandraCluster: %v", err)
			return false
		}

		if len(kc.Status.Datacenters) != 2 {
			return false
		}

		k8ssandraStatus, found := kc.Status.Datacenters[dc1Key.Name]
		if !found {
			t.Logf("status for datacenter %s not found", dc1Key)
			return false
		}

		condition := FindDatacenterCondition(k8ssandraStatus.Cassandra, cassdcapi.DatacenterReady)
		if condition == nil || condition.Status == corev1.ConditionFalse {
			t.Logf("k8ssandracluster status check failed: cassandra in %s is not ready", dc1Key.Name)
			return false
		}

		k8ssandraStatus, found = kc.Status.Datacenters[dc2Key.Name]
		if !found {
			t.Logf("status for datacenter %s not found", dc2Key)
			return false
		}

		condition = FindDatacenterCondition(k8ssandraStatus.Cassandra, cassdcapi.DatacenterReady)
		if condition == nil || condition.Status == corev1.ConditionFalse {
			t.Logf("k8ssandracluster status check failed: cassandra in %s is not ready", dc2Key.Name)
			return false
		}

		return true
	}, timeout, interval, "timed out waiting for K8ssandraCluster status update")

	// Disable purges
	kc = &api.K8ssandraCluster{}
	err = f.Get(ctx, kcKey, kc)
	require.NoError(err, "failed to get K8ssandraCluster")
	kc.Spec.Medusa.PurgeBackups = ptr.To(false)
	err = f.Update(ctx, kcKey, kc)
	require.NoError(err, "failed to patch K8ssandraCluster")

	// Check that the purge schedule is deleted
	checkNoPurgeSchedule(ctx, namespace, kc, dc1, f, f.DataPlaneContexts[0], require)
	checkNoPurgeSchedule(ctx, namespace, kc, dc2, f, f.DataPlaneContexts[1], require)

	// Test cluster deletion
	t.Log("deleting K8ssandraCluster")
	err = f.DeleteK8ssandraCluster(ctx, client.ObjectKey{Namespace: namespace, Name: kc.Name}, timeout, interval)
	require.NoError(err, "failed to delete K8ssandraCluster")
	f.AssertObjectDoesNotExist(ctx, t, dc1Key, &cassdcapi.CassandraDatacenter{}, timeout, interval)
}

// Check that all the Medusa related objects have been created and are in the expected state.
func checkMedusaObjectsCompliance(t *testing.T, f *framework.Framework, dc *cassdcapi.CassandraDatacenter, kc *api.K8ssandraCluster) {
	require := require.New(t)

	// Check containers presence
	initContainerIndex, found := cassandra.FindInitContainer(dc.Spec.PodTemplateSpec, "medusa-restore")
	require.True(found, fmt.Sprintf("%s doesn't have medusa-restore init container", dc.Name))
	_, foundConfig := cassandra.FindInitContainer(dc.Spec.PodTemplateSpec, "server-config-init")
	require.True(foundConfig, fmt.Sprintf("%s doesn't have server-config-init container", dc.Name))
	initContainer := dc.Spec.PodTemplateSpec.Spec.InitContainers[initContainerIndex]
	containerIndex, found := cassandra.FindContainer(dc.Spec.PodTemplateSpec, "medusa")
	require.True(found, fmt.Sprintf("%s doesn't have medusa container", dc.Name))
	mainContainer := dc.Spec.PodTemplateSpec.Spec.Containers[containerIndex]

	for _, container := range [](corev1.Container){initContainer, mainContainer} {
		// Check containers Image
		require.True(container.Image == fmt.Sprintf("docker.io/%s/cassandra-medusa:latest", medusaImageRepo), fmt.Sprintf("%s %s init container doesn't have the right image %s vs docker.io/%s/medusa:latest", dc.Name, container.Name, container.Image, medusaImageRepo))

		// Check volume mounts
		assert.True(t, f.ContainerHasVolumeMount(container, "server-config", "/etc/cassandra"), "Missing Volume Mount for medusa-restore server-config")
		assert.True(t, f.ContainerHasVolumeMount(container, "server-data", "/var/lib/cassandra"), "Missing Volume Mount for medusa-restore server-data")
		assert.True(t, f.ContainerHasVolumeMount(container, "podinfo", "/etc/podinfo"), "Missing Volume Mount for medusa-restore podinfo")
		assert.True(t, f.ContainerHasVolumeMount(container, cassandraUserSecret, "/etc/medusa-secrets"), "Missing Volume Mount for medusa-restore medusa-secrets")
		assert.True(t, f.ContainerHasVolumeMount(container, fmt.Sprintf("%s-medusa", kc.Name), "/etc/medusa"), "Missing Volume Mount for medusa-restore medusa config")

		// Check env vars
		if container.Name == "medusa" {
			assert.True(t, f.ContainerHasEnvVar(container, "MEDUSA_MODE", "GRPC"), "Wrong MEDUSA_MODE env var for medusa")
		} else {
			assert.True(t, f.ContainerHasEnvVar(container, "MEDUSA_MODE", "RESTORE"), "Wrong MEDUSA_MODE env var for medusa-restore")
		}
		assert.True(t, f.ContainerHasEnvVar(container, "MEDUSA_TMP_DIR", ""), "Missing MEDUSA_TMP_DIR env var for medusa-restore")
	}
}

func createSingleDcClusterWithMedusaConfigRef(t *testing.T, ctx context.Context, f *framework.Framework, namespace string) {
	require := require.New(t)

	t.Log("Creating Medusa Bucket secret")
	medusaSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      medusaBucketSecretName,
			Namespace: namespace,
		},
		StringData: map[string]string{
			"credentials": "some-credentials",
		},
	}
	// create the secret in the control plane
	err := f.Create(ctx, controlPlaneContextKey(medusaSecret, f.ControlPlaneContext), medusaSecret)
	require.NoError(err, fmt.Sprintf("failed to create secret in control plane %s", f.ControlPlaneContext))

	t.Log("Creating Medusa Configuration object")
	medusaConfig := MedusaConfig(medusaConfigName, namespace)
	medusaConfig.Spec.StorageProperties.StorageSecretRef = corev1.LocalObjectReference{Name: medusaBucketSecretName}
	medusaConfigKey := controlPlaneContextKey(medusaConfig, f.ControlPlaneContext)
	err = f.Create(ctx, medusaConfigKey, medusaConfig)

	require.NoError(err, "failed to create Medusa Configuration")
	require.Eventually(f.MedusaConfigExists(ctx, f.ControlPlaneContext, medusaConfigKey), timeout, interval)

	kc := &api.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace,
			Name:      k8ssandraClusterName,
		},
		Spec: api.K8ssandraClusterSpec{
			Cassandra: &api.CassandraClusterTemplate{
				DatacenterOptions: api.DatacenterOptions{
					ServerVersion: "3.11.14",
				},
				Datacenters: []api.CassandraDatacenterTemplate{
					dcTemplate("dc1", f.DataPlaneContexts[0]),
				},
			},
			Medusa: medusaTemplateWithConfigRefWithPrefix(medusaConfigName, prefixFromClusterSpec),
		},
	}
	require.NotNil(kc.Spec.Medusa.MedusaConfigurationRef)
	require.Equal(medusaConfigName, kc.Spec.Medusa.MedusaConfigurationRef.Name)

	t.Log("Creating k8ssandracluster with Medusa and a config ref")
	err = f.Client.Create(ctx, kc)
	require.NoError(err, "failed to create K8ssandraCluster")
	verifyReplicatedSecretReconciled(ctx, t, f, kc)

	t.Log("verify the config map exists and has the contents from the MedusaConfiguration object")
	verifyConfigMap(require, ctx, f, namespace, prefixFromClusterSpec, concurrentTransfersFromMedusaConfig, keyFilePresent)
}

func createSingleDcClusterWithoutStorageCredentials(t *testing.T, ctx context.Context, f *framework.Framework, namespace string) {
	require := require.New(t)

	t.Log("Creating Medusa Configuration object")
	medusaConfig := MedusaConfig(medusaConfigName, namespace)
	medusaConfig.Spec.StorageProperties.CredentialsType = medusa.CredentialsTypeRoleBased
	medusaConfigKey := controlPlaneContextKey(medusaConfig, f.ControlPlaneContext)
	err := f.Create(ctx, medusaConfigKey, medusaConfig)

	require.NoError(err, "failed to create Medusa Configuration")
	require.Eventually(f.MedusaConfigExists(ctx, f.ControlPlaneContext, medusaConfigKey), timeout, interval)

	kc := &api.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace,
			Name:      k8ssandraClusterName,
		},
		Spec: api.K8ssandraClusterSpec{
			Cassandra: &api.CassandraClusterTemplate{
				DatacenterOptions: api.DatacenterOptions{
					ServerVersion: "3.11.14",
				},
				Datacenters: []api.CassandraDatacenterTemplate{
					dcTemplate("dc1", f.DataPlaneContexts[0]),
				},
			},
			Medusa: medusaTemplateWithConfigRefWithPrefix(medusaConfigName, prefixFromClusterSpec),
		},
	}
	kc.Spec.Medusa.StorageProperties.StorageSecretRef.Name = ""
	require.NotNil(kc.Spec.Medusa.MedusaConfigurationRef)
	require.Equal(medusaConfigName, kc.Spec.Medusa.MedusaConfigurationRef.Name)

	t.Log("Creating k8ssandracluster with Medusa and a config ref")
	err = f.Client.Create(ctx, kc)
	require.NoError(err, "failed to create K8ssandraCluster")

	// even though we're not creating a storage secret, we still need this to happen so that the Medusa config map gets created
	verifyReplicatedSecretReconciled(ctx, t, f, kc)

	t.Log("verify the config map exists and has the contents from the MedusaConfiguration object")
	verifyConfigMap(require, ctx, f, namespace, prefixFromClusterSpec, concurrentTransfersFromMedusaConfig, keyFileAbsent)
}

func verifyConfigMap(r *require.Assertions, ctx context.Context, f *framework.Framework, namespace string, expectedPrefix string, expectedConcurrentTransfers int, keyFilePresent bool) {
	configMapName := fmt.Sprintf("%s-medusa", k8ssandraClusterName)
	configMapKey := framework.ClusterKey{NamespacedName: types.NamespacedName{Namespace: namespace, Name: configMapName}, K8sContext: f.DataPlaneContexts[0]}
	configMap := &corev1.ConfigMap{}
	r.Eventually(func() bool {
		if err := f.Get(ctx, configMapKey, configMap); err != nil {
			if errors.IsNotFound(err) {
				return false
			}
			r.NoError(err, "failed to get Medusa ConfigMap")
			return false
		}
		prefixCorrect := strings.Contains(configMap.Data["medusa.ini"], fmt.Sprintf("prefix = %s", expectedPrefix))
		concurrentTransfersCorrect := strings.Contains(configMap.Data["medusa.ini"], fmt.Sprintf("concurrent_transfers = %d", expectedConcurrentTransfers))
		keyFileCorrect := strings.Contains(configMap.Data["medusa.ini"], "key_file = /etc/medusa-secrets/credentials") == keyFilePresent
		return prefixCorrect && concurrentTransfersCorrect && keyFileCorrect
	}, timeout, interval, "Medusa ConfigMap doesn't have the right content")
}

func creatingSingleDcClusterWithoutPrefixInClusterSpecFails(t *testing.T, ctx context.Context, f *framework.Framework, namespace string) {
	require := require.New(t)

	// make a cluster spec without the prefix
	kcFirstAttempt := &api.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace,
			Name:      k8ssandraClusterName,
		},
		Spec: api.K8ssandraClusterSpec{
			Cassandra: &api.CassandraClusterTemplate{
				DatacenterOptions: api.DatacenterOptions{
					ServerVersion: "3.11.14",
				},
				Datacenters: []api.CassandraDatacenterTemplate{
					dcTemplate("dc1", f.DataPlaneContexts[0]),
				},
			},
			Medusa: medusaTemplateWithConfigRefWithoutPrefix(medusaConfigName),
		},
	}
	require.NotNil(kcFirstAttempt.Spec.Medusa.MedusaConfigurationRef)
	require.Equal(medusaConfigName, kcFirstAttempt.Spec.Medusa.MedusaConfigurationRef.Name)
	require.Equal("", kcFirstAttempt.Spec.Medusa.StorageProperties.Prefix)
	kcSecondAttempt := kcFirstAttempt.DeepCopy()

	// submit the cluster for creation
	t.Log("Creating k8ssandracluster with Medusa but without MedusaConfig and without a prefix in the cluster spec")
	err := f.Client.Create(ctx, kcFirstAttempt)
	require.Error(err, "creating a cluster without Medusa's storage prefix should not happen")

	// create the MedusaConfiguration object
	t.Log("Creating Medusa Configuration object")
	medusaConfigKey := framework.ClusterKey{NamespacedName: types.NamespacedName{Namespace: namespace, Name: medusaConfigName}, K8sContext: f.DataPlaneContexts[0]}
	err = f.Create(ctx, medusaConfigKey, MedusaConfig(medusaConfigName, namespace))
	require.NoError(err, "failed to create Medusa Configuration")
	require.Eventually(f.MedusaConfigExists(ctx, f.DataPlaneContexts[0], medusaConfigKey), timeout, interval)

	// add a reference to the MedusaConfiguration object to the cluster spec
	kcSecondAttempt.Spec.Medusa.MedusaConfigurationRef.Name = medusaConfigName

	// confirm the prefix in the storage properties is still empty
	require.Equal("", kcSecondAttempt.Spec.Medusa.StorageProperties.Prefix)

	// retry creating the cluster
	t.Log("Creating k8ssandracluster with Medusa and MedusaConfig but without a prefix in the cluster spec")
	err = f.Client.Create(ctx, kcSecondAttempt)
	require.Error(err, "creating a cluster without Medusa's storage prefix should not happen if the MedusaConfig object exists")
}

func controlPlaneContextKey(object metav1.Object, contextName string) framework.ClusterKey {
	return framework.ClusterKey{NamespacedName: utils.GetKey(object), K8sContext: contextName}
}

func dataPlaneContextKey(f *framework.Framework, object metav1.Object, dataPlaneContextIndex int) framework.ClusterKey {
	return framework.ClusterKey{NamespacedName: utils.GetKey(object), K8sContext: f.DataPlaneContexts[dataPlaneContextIndex]}
}

func createMultiDcClusterWithReplicatedSecrets(t *testing.T, ctx context.Context, f *framework.Framework, namespace string) {
	require := require.New(t)

	clusterName := "test-cluster"
	originalConfigName := "test-config"
	secretName := fmt.Sprintf("%s-bucket-key", originalConfigName)

	// create a storage secret, then a MedusaConfiguration that points to it
	// the ReplicatedSecrets controller is not loaded in env tests, so we "mock" it by replicating the secrets manually
	medusaSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:        secretName,
			Namespace:   namespace,
			Labels:      map[string]string{"existingLabel": "existingValue"},
			Annotations: map[string]string{"overWrittenAnnotation": "valueFromSecret"},
		},
		StringData: map[string]string{
			"credentials": "some-credentials",
		},
	}
	// create the secret in the control plane
	cpMedusaSecret := medusaSecret.DeepCopy()
	err := f.Create(ctx, controlPlaneContextKey(cpMedusaSecret, f.ControlPlaneContext), cpMedusaSecret)
	require.NoError(err, fmt.Sprintf("failed to create secret in control plane %s", f.ControlPlaneContext))
	//create the secret in the data planes
	for i, n := range f.DataPlaneContexts {
		dpMedusaSecret := medusaSecret.DeepCopy()
		dpMedusaSecret.Name = secretName
		err := f.Create(ctx, dataPlaneContextKey(f, dpMedusaSecret, i), dpMedusaSecret)
		require.NoError(err, fmt.Sprintf("failed to create secret in context %d (%s)", i, n))
	}

	// create medusa config in the control plane only
	medusaConfig := MedusaConfig(originalConfigName, namespace)
	medusaConfig.Spec.StorageProperties.StorageSecretRef = corev1.LocalObjectReference{
		Name: secretName,
	}
	cpMedusaConfig := medusaConfig.DeepCopy()
	err = f.Create(ctx, controlPlaneContextKey(cpMedusaConfig, f.ControlPlaneContext), cpMedusaConfig)
	require.NoError(err, fmt.Sprintf("failed to create MedusaConfiguration in control plane %s", f.ControlPlaneContext))

	// create a 2-dc K8ssandraCluster with Medusa featuring the reference to the above MedusaConfiguration
	kc := &api.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{
			Name:      clusterName,
			Namespace: namespace,
		},
		Spec: api.K8ssandraClusterSpec{
			Cassandra: &api.CassandraClusterTemplate{
				DatacenterOptions: api.DatacenterOptions{
					ServerVersion: "3.11.14",
				},
				Datacenters: []api.CassandraDatacenterTemplate{
					dcTemplate("dc1", f.DataPlaneContexts[1]),
					dcTemplate("dc2", f.DataPlaneContexts[2]),
				},
				Meta: k8ssandrameta.CassandraClusterMeta{
					CommonLabels:      map[string]string{"newLabel": "newLabelValue"},
					CommonAnnotations: map[string]string{"overWrittenAnnotation": "valueFromCommonMeta"},
				},
			},
			Medusa: &medusaapi.MedusaClusterTemplate{
				MedusaConfigurationRef: corev1.ObjectReference{
					Name: originalConfigName,
				},
				StorageProperties: medusaapi.Storage{
					StorageProvider: "s3_compatible",
					BucketName:      "not-real",
					Prefix:          "some-prefix",
				},
			},
		},
	}
	err = f.Client.Create(ctx, kc)
	require.NoError(err, "failed to create K8ssandraCluster")

	verifySuperuserSecretCreated(ctx, t, f, kc)
	verifySuperuserSecretLabels(ctx, t, f, kc)
	verifyReplicatedSecretReconciled(ctx, t, f, kc)

	// crate the first DC
	dc1Key := framework.ClusterKey{NamespacedName: types.NamespacedName{Namespace: namespace, Name: "dc1"}, K8sContext: f.DataPlaneContexts[1]}
	require.Eventually(f.DatacenterExists(ctx, dc1Key), timeout, interval)

	// mark the first DC as ready
	t.Log("update dc1 status to ready")
	err = f.SetDatacenterStatusReady(ctx, dc1Key)
	require.NoError(err, "failed to update dc1 status to ready")

	// create the second DC
	dc2Key := framework.ClusterKey{NamespacedName: types.NamespacedName{Namespace: namespace, Name: "dc2"}, K8sContext: f.DataPlaneContexts[2]}
	require.Eventually(f.DatacenterExists(ctx, dc2Key), timeout, interval)

	// verify the copied secret is mounted in the pods
	verifyBucketSecretMounted(ctx, t, f, dc1Key, secretName, clusterName)
	verifyBucketSecretMounted(ctx, t, f, dc2Key, secretName, clusterName)

	// verify the cluster's spec still contains the correct value
	// which is empty because we used MedusaConfigRef
	// merged it at runtime but never persisted to the k8ssandraCluster object
	kc = &api.K8ssandraCluster{}
	err = f.Client.Get(ctx, types.NamespacedName{Namespace: namespace, Name: clusterName}, kc)
	require.NoError(err, "failed to get K8ssandraCluster")
	require.Equal("", kc.Spec.Medusa.StorageProperties.StorageSecretRef.Name)
}

func verifyBucketSecretMounted(ctx context.Context, t *testing.T, f *framework.Framework, dcKey framework.ClusterKey, clusterSecretName string, clusterName string) {
	require := require.New(t)

	// fetch the DC spec
	dc := &cassdcapi.CassandraDatacenter{}
	err := f.Get(ctx, dcKey, dc)
	require.NoError(err, fmt.Sprintf("failed to get %s", dcKey.Name))

	// fetch medusa container
	containerIndex, found := cassandra.FindContainer(dc.Spec.PodTemplateSpec, "medusa")
	require.True(found, fmt.Sprintf("%s doesn't have medusa container", dc.Name))
	medusaContainer := dc.Spec.PodTemplateSpec.Spec.Containers[containerIndex]

	// check its mount
	assert.True(t, f.ContainerHasVolumeMount(medusaContainer, clusterName+"-"+clusterSecretName, "/etc/medusa-secrets"), "Missing Volume Mount for Medusa bucket key")
}

func createSingleDcClusterWithManagementApiSecured(t *testing.T, ctx context.Context, f *framework.Framework, namespace string) {
	require := require.New(t)
	kc := &api.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace,
			Name:      k8ssandraClusterName,
		},
		Spec: api.K8ssandraClusterSpec{
			Cassandra: &api.CassandraClusterTemplate{
				DatacenterOptions: api.DatacenterOptions{
					ServerVersion: "4.0.12",
					ManagementApiAuth: &cassdcapi.ManagementApiAuthConfig{
						Manual: &cassdcapi.ManagementApiAuthManualConfig{
							ClientSecretName: "test-client-secret",
						},
					},
				},
				Datacenters: []api.CassandraDatacenterTemplate{
					dcTemplate("dc1", f.DataPlaneContexts[0]),
				},
			},
			Medusa: medusaTemplateWithoutConfigRef(),
		},
	}

	require.NoError(f.Client.Create(ctx, kc))
	verifyReplicatedSecretReconciled(ctx, t, f, kc)

	dc1Key := framework.ClusterKey{NamespacedName: types.NamespacedName{Namespace: namespace, Name: "dc1"}, K8sContext: f.DataPlaneContexts[0]}
	require.Eventually(f.DatacenterExists(ctx, dc1Key), timeout, interval)

	dc := &cassdcapi.CassandraDatacenter{}
	require.NoError(f.Get(ctx, dc1Key, dc))

	checkMedusaObjectsCompliance(t, f, dc, kc)

	containerIndex, found := cassandra.FindContainer(dc.Spec.PodTemplateSpec, "medusa")
	require.True(found, fmt.Sprintf("%s doesn't have medusa container", dc.Name))
	mainContainer := dc.Spec.PodTemplateSpec.Spec.Containers[containerIndex]

	require.True(f.ContainerHasVolumeMount(mainContainer, "mgmt-encryption", "/etc/encryption/mgmt"))

	volumeIndex, foundMgmtEncryptionClient := cassandra.FindVolume(dc.Spec.PodTemplateSpec, "mgmt-encryption")
	require.True(foundMgmtEncryptionClient)
	vol := dc.Spec.PodTemplateSpec.Spec.Volumes[volumeIndex]
	require.Equal(kc.Spec.Cassandra.ManagementApiAuth.Manual.ClientSecretName, vol.Secret.SecretName)

	// DC was not updated to Ready, so no purge schedule was created
	checkNoPurgeSchedule(ctx, namespace, kc, dc, f, f.DataPlaneContexts[0], require)
}

func checkPurgeSchedule(t *testing.T, ctx context.Context, namespace string, kc *api.K8ssandraCluster, dc *cassdcapi.CassandraDatacenter, f *framework.Framework, dataPlaneContext string) {
	purgeSchedule := &medusaapi.MedusaBackupSchedule{}
	purgeScheduleKey := framework.ClusterKey{NamespacedName: types.NamespacedName{Namespace: namespace, Name: medusa.MedusaPurgeScheduleName(kc.SanitizedName(), dc.DatacenterName())}, K8sContext: dataPlaneContext}
	// Verify CassandraDatacenter was deleted
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		require.NoError(t, f.Get(ctx, purgeScheduleKey, purgeSchedule))
		require.Equal(t, purgeSchedule.Spec.OperationType, string(medusaapi.OperationTypePurge))
		require.Equal(t, purgeSchedule.Spec.CronSchedule, "0 0 * * *")
	}, timeout, interval, "CassandraDatacenter should be deleted")
}

func checkNoPurgeSchedule(ctx context.Context, namespace string, kc *api.K8ssandraCluster, dc *cassdcapi.CassandraDatacenter, f *framework.Framework, dataPlaneContext string, require *require.Assertions) {
	purgeScheduleKey := framework.ClusterKey{NamespacedName: types.NamespacedName{Namespace: namespace, Name: medusa.MedusaPurgeScheduleName(kc.SanitizedName(), dc.DatacenterName())}, K8sContext: dataPlaneContext}
	purgeSchedule := &medusaapi.MedusaBackupSchedule{}
	require.Eventually(func() bool {
		err := f.Get(ctx, purgeScheduleKey, purgeSchedule)
		return errors.IsNotFound(err)
	}, timeout, interval, "Purge schedule should not exist")
}

// medusaConfigurationChangeTriggersReconcile verifies that a spec change to a MedusaConfiguration
// object causes the K8ssandraCluster that references it to reconcile. This exercises the
// field-index-based Watch registered in SetupWithManager.
func medusaConfigurationChangeTriggersReconcile(t *testing.T, ctx context.Context, f *framework.Framework, namespace string) {
	require := require.New(t)
	fmt.Printf("namespace: %v \n", namespace)
	t.Log("Creating Medusa bucket secret")
	medusaSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      medusaBucketSecretName,
			Namespace: namespace,
		},
		StringData: map[string]string{
			"credentials": "some-credentials",
		},
	}
	err := f.Create(ctx, controlPlaneContextKey(medusaSecret, f.ControlPlaneContext), medusaSecret)
	require.NoError(err, "failed to create Medusa bucket secret")

	t.Log("Creating initial MedusaConfiguration")
	medusaConfig := MedusaConfig(medusaConfigName, namespace)
	medusaConfig.Spec.StorageProperties.StorageSecretRef = corev1.LocalObjectReference{Name: medusaBucketSecretName}
	medusaConfigKey := controlPlaneContextKey(medusaConfig, f.ControlPlaneContext)
	err = f.Create(ctx, medusaConfigKey, medusaConfig)
	require.NoError(err, "failed to create MedusaConfiguration")
	require.Eventually(f.MedusaConfigExists(ctx, f.ControlPlaneContext, medusaConfigKey), timeout, interval)

	kc := &api.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: namespace,
			Name:      k8ssandraClusterName,
		},
		Spec: api.K8ssandraClusterSpec{
			Cassandra: &api.CassandraClusterTemplate{
				DatacenterOptions: api.DatacenterOptions{
					ServerVersion: "3.11.14",
				},
				Datacenters: []api.CassandraDatacenterTemplate{
					dcTemplate("dc1", f.DataPlaneContexts[0]),
				},
			},
			Medusa: medusaTemplateWithConfigRefWithPrefix(medusaConfigName, prefixFromClusterSpec),
		},
	}

	t.Log("Creating K8ssandraCluster referencing the MedusaConfiguration")
	err = f.Client.Create(ctx, kc)
	require.NoError(err, "failed to create K8ssandraCluster")
	verifyReplicatedSecretReconciled(ctx, t, f, kc)

	t.Log("Verifying configmap reflects the initial MedusaConfiguration values")
	verifyConfigMap(require, ctx, f, namespace, prefixFromClusterSpec, concurrentTransfersFromMedusaConfig, keyFilePresent)

	t.Log("Patching MedusaConfiguration with a new concurrentTransfers value")
	updatedTransfers := concurrentTransfersFromMedusaConfig + 5
	current := &medusaapi.MedusaConfiguration{}
	err = f.Get(ctx, medusaConfigKey, current)
	require.NoError(err, "failed to fetch MedusaConfiguration before patch")
	patch := client.MergeFrom(current.DeepCopy())
	current.Spec.StorageProperties.ConcurrentTransfers = updatedTransfers
	err = f.Patch(ctx, current, patch, medusaConfigKey)
	require.NoError(err, "failed to patch MedusaConfiguration")

	t.Log("Verifying configmap is updated after MedusaConfiguration spec change")
	verifyConfigMap(require, ctx, f, namespace, prefixFromClusterSpec, updatedTransfers, keyFilePresent)
}

// pitrChangeRollsPods checks that a change to spec.medusa.pitr changes the pod template of the
// CassandraDatacenter. cass-operator, which is not part of envtest, rolls the pods on such a change.
func pitrChangeRollsPods(t *testing.T, ctx context.Context, f *framework.Framework, namespace string) {
	require := require.New(t)

	kc := &api.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{Namespace: namespace, Name: k8ssandraClusterName},
		Spec: api.K8ssandraClusterSpec{
			Cassandra: &api.CassandraClusterTemplate{
				DatacenterOptions: api.DatacenterOptions{ServerVersion: "3.11.14"},
				Datacenters:       []api.CassandraDatacenterTemplate{dcTemplate("dc1", f.DataPlaneContexts[0])},
			},
			Medusa: medusaTemplateWithoutConfigRef(),
		},
	}
	require.NoError(f.Client.Create(ctx, kc), "failed to create K8ssandraCluster")
	verifyReplicatedSecretReconciled(ctx, t, f, kc)

	dcKey := framework.ClusterKey{NamespacedName: types.NamespacedName{Namespace: namespace, Name: "dc1"}, K8sContext: f.DataPlaneContexts[0]}
	require.Eventually(f.DatacenterExists(ctx, dcKey), timeout, interval)

	// podHash returns the pod template annotation and whether it is set.
	podHash := func() (string, bool) {
		dc := &cassdcapi.CassandraDatacenter{}
		if err := f.Get(ctx, dcKey, dc); err != nil || dc.Spec.PodTemplateSpec == nil {
			return "", false
		}
		hash, found := dc.Spec.PodTemplateSpec.Annotations[medusa.MedusaPitrHashAnnotation]
		return hash, found
	}
	setPitr := func(pitr *medusaapi.PitrConfig) {
		require.NoError(f.PatchK8ssandraCluster(ctx, client.ObjectKey{Namespace: namespace, Name: k8ssandraClusterName}, func(kc *api.K8ssandraCluster) {
			kc.Spec.Medusa.Pitr = pitr
		}))
	}
	// waitForHash waits for a hash that differs from previous.
	waitForHash := func(previous string) {
		require.Eventually(func() bool {
			h, found := podHash()
			return found && h != previous
		}, timeout, interval, "pod template hash did not change")
	}

	t.Log("pitr unset: no annotation")
	_, found := podHash()
	require.False(found, "pod template must not carry the pitr hash when pitr is unset")

	t.Log("enable pitr: annotation appears")
	setPitr(&medusaapi.PitrConfig{Enabled: true, ArchiveIntervalSeconds: ptr.To(30)})
	waitForHash("")
	first, _ := podHash()

	t.Log("change archiveIntervalSeconds: annotation changes")
	setPitr(&medusaapi.PitrConfig{Enabled: true, ArchiveIntervalSeconds: ptr.To(60)})
	waitForHash(first)

	t.Log("remove pitr: annotation disappears")
	setPitr(nil)
	require.Eventually(func() bool {
		_, found := podHash()
		return !found
	}, timeout, interval, "pod template hash was not removed")
}

func TestReconcileMedusaConfigMapRequeuesOnAlreadyExists(t *testing.T) {
	kc := &api.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{Name: "test", Namespace: "test"},
		Spec:       api.K8ssandraClusterSpec{Medusa: medusaTemplateWithoutConfigRef()},
	}
	dataPlane := fake.NewClientBuilder().WithInterceptorFuncs(interceptor.Funcs{
		Create: func(_ context.Context, _ client.WithWatch, obj client.Object, _ ...client.CreateOption) error {
			return errors.NewAlreadyExists(corev1.Resource("configmaps"), obj.GetName())
		},
	}).Build()
	r := &K8ssandraClusterReconciler{
		ReconcilerConfig: &config.ReconcilerConfig{DefaultDelay: time.Second},
	}

	res := r.reconcileMedusaConfigMap(t.Context(), dataPlane, kc, &cassandra.DatacenterConfig{}, logr.Discard(), kc.Namespace)
	require.True(t, res.IsRequeue())
	ctrlResult, err := res.Output()
	require.NoError(t, err)
	require.Equal(t, r.DefaultDelay, ctrlResult.RequeueAfter)
}

func TestPitrDisableKeepsTerminatingPodsConfig(t *testing.T) {
	for _, tc := range []struct {
		name     string
		disabled *medusaapi.PitrConfig
	}{
		{name: "disable PITR", disabled: &medusaapi.PitrConfig{Enabled: false}},
		{name: "remove PITR"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			kc := &api.K8ssandraCluster{
				ObjectMeta: metav1.ObjectMeta{Name: "test", Namespace: "test"},
				Spec: api.K8ssandraClusterSpec{
					Cassandra: &api.CassandraClusterTemplate{},
					Medusa:    medusaTemplateWithoutConfigRef(),
				},
			}
			scheme := runtime.NewScheme()
			require.NoError(t, corev1.AddToScheme(scheme))
			require.NoError(t, batchv1.AddToScheme(scheme))
			dataPlane := fake.NewClientBuilder().WithScheme(scheme).Build()
			r := &K8ssandraClusterReconciler{
				Client:           dataPlane,
				ReconcilerConfig: &config.ReconcilerConfig{},
				ImageRegistry:    getTestImageRegistry(),
			}

			reconcile := func() (*corev1.ConfigMap, []corev1.KeyToPath) {
				t.Helper()
				dc := &cassandra.DatacenterConfig{}
				res := r.reconcileMedusa(ctx, kc, dc, dataPlane, logr.Discard())
				require.NoError(t, res.GetError())
				require.False(t, res.Completed())
				index, found := cassandra.FindVolume(&dc.PodTemplateSpec, "test-medusa")
				require.True(t, found)
				source := dc.PodTemplateSpec.Spec.Volumes[index].ConfigMap
				require.NotNil(t, source)
				require.Equal(t, "test-medusa", source.Name)
				config := &corev1.ConfigMap{}
				require.NoError(t, dataPlane.Get(ctx, client.ObjectKey{Namespace: kc.Namespace, Name: source.Name}, config))
				return config, source.Items
			}

			initialConfig, initialItems := reconcile()
			require.Empty(t, initialItems)
			require.NotContains(t, initialConfig.Data, medusa.MedusaPitrConfigKey)

			kc.Spec.Medusa.Pitr = &medusaapi.PitrConfig{Enabled: true, ArchiveIntervalSeconds: ptr.To(10)}
			enabledConfig, enabledItems := reconcile()
			require.Equal(t, []corev1.KeyToPath{{Key: medusa.MedusaPitrConfigKey, Path: "medusa.ini"}}, enabledItems)
			require.Equal(t, initialConfig.Data["medusa.ini"], enabledConfig.Data["medusa.ini"])
			require.Contains(t, enabledConfig.Data[medusa.MedusaPitrConfigKey], "[pitr]")

			kc.Spec.Medusa.Pitr = tc.disabled
			kc.Spec.Medusa.StorageProperties.BucketName = "updated-bucket"
			disabledConfig, disabledItems := reconcile()
			require.Empty(t, disabledItems)
			require.Contains(t, disabledConfig.Data["medusa.ini"], "bucket_name = updated-bucket")
			require.NotContains(t, disabledConfig.Data["medusa.ini"], "[pitr]")
			require.Equal(t, enabledConfig.Data[medusa.MedusaPitrConfigKey], disabledConfig.Data[medusa.MedusaPitrConfigKey])

			reconciledConfig, _ := reconcile()
			require.Equal(t, disabledConfig.ResourceVersion, reconciledConfig.ResourceVersion)
			configMaps := &corev1.ConfigMapList{}
			require.NoError(t, dataPlane.List(ctx, configMaps, client.InNamespace(kc.Namespace)))
			require.Len(t, configMaps.Items, 1)
		})
	}
}

func TestPurgeScheduleCopiesConcurrencyAnnotation(t *testing.T) {
	ctx := t.Context()
	scheme := runtime.NewScheme()
	require.NoError(t, cassdcapi.AddToScheme(scheme))
	require.NoError(t, medusaapi.AddToScheme(scheme))

	dc := &cassdcapi.CassandraDatacenter{ObjectMeta: metav1.ObjectMeta{Name: "dc1", Namespace: "test", UID: "dc1"}}
	kc := &api.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{Name: "test", Namespace: "test"},
		Spec:       api.K8ssandraClusterSpec{Medusa: &medusaapi.MedusaClusterTemplate{}},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(dc).Build()
	r := &K8ssandraClusterReconciler{ReconcilerConfig: &config.ReconcilerConfig{DefaultDelay: time.Second}, Scheme: scheme}
	scheduleKey := types.NamespacedName{Namespace: dc.Namespace, Name: medusa.MedusaPurgeScheduleName(kc.SanitizedName(), dc.DatacenterName())}

	reconcileSchedule := func() *medusaapi.MedusaBackupSchedule {
		require.False(t, r.reconcileMedusaPurgeSchedule(ctx, kc, dc, c, logr.Discard()).Completed())
		schedule := &medusaapi.MedusaBackupSchedule{}
		require.NoError(t, c.Get(ctx, scheduleKey, schedule))
		return schedule
	}

	require.NotContains(t, reconcileSchedule().Annotations, medusa.MedusaTaskConcurrencyAnnotation)

	// Setting the annotation on an existing cluster updates the existing schedule.
	kc.Annotations = map[string]string{medusa.MedusaTaskConcurrencyAnnotation: string(medusa.TaskConcurrencyRack)}
	require.Equal(t, string(medusa.TaskConcurrencyRack), reconcileSchedule().Annotations[medusa.MedusaTaskConcurrencyAnnotation])

	// Removing it goes back to the default.
	kc.Annotations = nil
	require.NotContains(t, reconcileSchedule().Annotations, medusa.MedusaTaskConcurrencyAnnotation)
}
