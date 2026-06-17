package medusa

import (
	"os"
	"path/filepath"
	"strings"
	sync "sync"
	"testing"

	"github.com/go-logr/logr"
	cassdcapi "github.com/k8ssandra/cass-operator/apis/cassandra/v1beta1"
	cassimages "github.com/k8ssandra/cass-operator/pkg/images"
	api "github.com/k8ssandra/k8ssandra-operator/apis/k8ssandra/v1alpha1"
	medusaapi "github.com/k8ssandra/k8ssandra-operator/apis/medusa/v1alpha1"
	"github.com/k8ssandra/k8ssandra-operator/pkg/cassandra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
)

func TestMedusaIni(t *testing.T) {
	t.Run("Full", testMedusaIniFull)
	t.Run("NoPrefix", testMedusaIniNoPrefix)
	t.Run("ZeroConcurrentTransfers", testMedusaIniZeroConcurrentTransfers)
	t.Run("Secured", testMedusaIniSecured)
	t.Run("Unsecured", testMedusaIniUnsecured)
	t.Run("MissingOptional", testMedusaIniMissingOptionalSettings)
	t.Run("SecuredDcLevelSetting", testMedusaIniSecuredDcLevelSetting)
}

func testMedusaIniFull(t *testing.T) {
	kc := &api.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "test",
		},
		Spec: api.K8ssandraClusterSpec{
			Cassandra: &api.CassandraClusterTemplate{
				DatacenterOptions: api.DatacenterOptions{
					ServerVersion: "3.11.14",
				},
				Datacenters: []api.CassandraDatacenterTemplate{
					{
						Meta: api.EmbeddedObjectMeta{
							Name: "dc1",
						},
						K8sContext: "k8sCtx0",
						Size:       3,
						DatacenterOptions: api.DatacenterOptions{
							ServerVersion: "3.11.14",
						},
					},
				},
			},
			Medusa: &medusaapi.MedusaClusterTemplate{
				StorageProperties: medusaapi.Storage{
					StorageProvider: "s3",
					StorageSecretRef: corev1.LocalObjectReference{
						Name: "secret",
					},
					BucketName:               "bucket",
					Prefix:                   "prefix",
					MaxBackupAge:             10,
					MaxBackupCount:           20,
					ApiProfile:               "default",
					TransferMaxBandwidth:     "100MB/s",
					ConcurrentTransfers:      2,
					MultiPartUploadThreshold: 204857600,
					MultiPartChunkSize:       10485760,
					Host:                     "192.168.0.1",
					Region:                   "us-east-1",
					Port:                     9001,
					Secure:                   false,
					BackupGracePeriodInDays:  7,
				},
				ServiceProperties: medusaapi.Service{
					GrpcPort: 55055,
					Encryption: &medusaapi.GRPCEncryption{
						ServerSecretName: "mgmt-api-server-certs",
						ClientSecretName: "mgmt-api-client-certs",
					},
				},
				CassandraUserSecretRef: corev1.LocalObjectReference{
					Name: "test-superuser",
				},
			},
		},
	}

	dcConfig := cassandra.Coalesce(kc.CassClusterName(), kc.Spec.Cassandra.DeepCopy(), kc.Spec.Cassandra.Datacenters[0].DeepCopy())
	medusaIni := CreateMedusaIni(kc, dcConfig)

	assert.Contains(t, medusaIni, "storage_provider = s3")
	assert.Contains(t, medusaIni, "bucket_name = bucket")
	assert.Contains(t, medusaIni, "prefix = prefix")
	assert.Contains(t, medusaIni, "max_backup_age = 10")
	assert.Contains(t, medusaIni, "max_backup_count = 20")
	assert.Contains(t, medusaIni, "api_profile = default")
	assert.Contains(t, medusaIni, "transfer_max_bandwidth = 100MB/s")
	assert.Contains(t, medusaIni, "concurrent_transfers = 2")
	assert.Contains(t, medusaIni, "multi_part_upload_threshold = 204857600")
	assert.Contains(t, medusaIni, "multipart_chunksize = 10485760")
	assert.Contains(t, medusaIni, "host = 192.168.0.1")
	assert.Contains(t, medusaIni, "region = us-east-1")
	assert.Contains(t, medusaIni, "port = 9001")
	assert.Contains(t, medusaIni, "secure = False")
	assert.Contains(t, medusaIni, "backup_grace_period_in_days = 7")
	assert.Contains(t, medusaIni, "port = 55055")
	assert.Contains(t, medusaIni, "ca_cert = /etc/certificates/grpc-server-certs/ca.crt")
	assert.Contains(t, medusaIni, "tls_cert = /etc/certificates/grpc-server-certs/tls.crt")
	assert.Contains(t, medusaIni, "tls_key = /etc/certificates/grpc-server-certs/tls.key")
}

func testMedusaIniNoPrefix(t *testing.T) {
	kc := &api.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "demo",
		},
		Spec: api.K8ssandraClusterSpec{
			Cassandra: &api.CassandraClusterTemplate{
				DatacenterOptions: api.DatacenterOptions{
					ServerVersion: "3.11.14",
				},
				Datacenters: []api.CassandraDatacenterTemplate{
					{
						Meta: api.EmbeddedObjectMeta{
							Name: "dc1",
						},
						K8sContext: "k8sCtx0",
						Size:       3,
						DatacenterOptions: api.DatacenterOptions{
							ServerVersion: "3.11.14",
						},
					},
				},
			},
			Medusa: &medusaapi.MedusaClusterTemplate{
				StorageProperties: medusaapi.Storage{
					StorageProvider: "s3",
					StorageSecretRef: corev1.LocalObjectReference{
						Name: "secret",
					},
					BucketName:               "bucket",
					MaxBackupAge:             10,
					MaxBackupCount:           20,
					ApiProfile:               "default",
					TransferMaxBandwidth:     "100MB/s",
					ConcurrentTransfers:      2,
					MultiPartUploadThreshold: 204857600,
					Host:                     "192.168.0.1",
					Region:                   "us-east-1",
					Port:                     9001,
					Secure:                   false,
					BackupGracePeriodInDays:  7,
				},
				CassandraUserSecretRef: corev1.LocalObjectReference{
					Name: "test-superuser",
				},
			},
		},
	}

	dcConfig := cassandra.Coalesce(kc.CassClusterName(), kc.Spec.Cassandra.DeepCopy(), kc.Spec.Cassandra.Datacenters[0].DeepCopy())
	medusaIni := CreateMedusaIni(kc, dcConfig)

	assert.Contains(t, medusaIni, "storage_provider = s3")
	assert.Contains(t, medusaIni, "bucket_name = bucket")
	assert.Contains(t, medusaIni, "prefix = demo")
	assert.Contains(t, medusaIni, "max_backup_age = 10")
	assert.Contains(t, medusaIni, "max_backup_count = 20")
	assert.Contains(t, medusaIni, "api_profile = default")
	assert.Contains(t, medusaIni, "transfer_max_bandwidth = 100MB/s")
	assert.Contains(t, medusaIni, "concurrent_transfers = 2")
	assert.Contains(t, medusaIni, "multi_part_upload_threshold = 204857600")
	assert.Contains(t, medusaIni, "host = 192.168.0.1")
	assert.Contains(t, medusaIni, "region = us-east-1")
	assert.Contains(t, medusaIni, "port = 9001")
	assert.Contains(t, medusaIni, "secure = False")
	assert.Contains(t, medusaIni, "backup_grace_period_in_days = 7")
	assert.Contains(t, medusaIni, "cassandra_url = http://127.0.0.1:8080/api/v0/ops/node/snapshots")
}

func testMedusaIniZeroConcurrentTransfers(t *testing.T) {
	kc := &api.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "demo",
		},
		Spec: api.K8ssandraClusterSpec{
			Cassandra: &api.CassandraClusterTemplate{
				DatacenterOptions: api.DatacenterOptions{
					ServerVersion: "3.11.14",
				},
				Datacenters: []api.CassandraDatacenterTemplate{
					{
						Meta: api.EmbeddedObjectMeta{
							Name: "dc1",
						},
						K8sContext: "k8sCtx0",
						Size:       3,
						DatacenterOptions: api.DatacenterOptions{
							ServerVersion: "3.11.14",
						},
					},
				},
			},
			Medusa: &medusaapi.MedusaClusterTemplate{
				StorageProperties: medusaapi.Storage{
					StorageProvider: "s3",
					StorageSecretRef: corev1.LocalObjectReference{
						Name: "secret",
					},
					BucketName:               "bucket",
					MaxBackupAge:             10,
					MaxBackupCount:           20,
					ApiProfile:               "default",
					TransferMaxBandwidth:     "100MB/s",
					ConcurrentTransfers:      0,
					MultiPartUploadThreshold: 204857600,
					MultiPartChunkSize:       10485760,
					Host:                     "192.168.0.1",
					Region:                   "us-east-1",
					Port:                     9001,
					Secure:                   false,
					BackupGracePeriodInDays:  7,
				},
				CassandraUserSecretRef: corev1.LocalObjectReference{
					Name: "test-superuser",
				},
			},
		},
	}

	dcConfig := cassandra.Coalesce(kc.CassClusterName(), kc.Spec.Cassandra.DeepCopy(), kc.Spec.Cassandra.Datacenters[0].DeepCopy())
	medusaIni := CreateMedusaIni(kc, dcConfig)

	assert.Contains(t, medusaIni, "storage_provider = s3")
	assert.Contains(t, medusaIni, "bucket_name = bucket")
	assert.Contains(t, medusaIni, "prefix = demo")
	assert.Contains(t, medusaIni, "max_backup_age = 10")
	assert.Contains(t, medusaIni, "max_backup_count = 20")
	assert.Contains(t, medusaIni, "api_profile = default")
	assert.Contains(t, medusaIni, "transfer_max_bandwidth = 100MB/s")
	assert.Contains(t, medusaIni, "concurrent_transfers = 1")
	assert.Contains(t, medusaIni, "multi_part_upload_threshold = 204857600")
	assert.Contains(t, medusaIni, "multipart_chunksize = 10485760")
	assert.Contains(t, medusaIni, "host = 192.168.0.1")
	assert.Contains(t, medusaIni, "region = us-east-1")
	assert.Contains(t, medusaIni, "port = 9001")
	assert.Contains(t, medusaIni, "secure = False")
	assert.Contains(t, medusaIni, "backup_grace_period_in_days = 7")
	assert.Contains(t, medusaIni, "cassandra_url = http://127.0.0.1:8080/api/v0/ops/node/snapshots")
}

func testMedusaIniSecured(t *testing.T) {
	kc := &api.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "demo",
		},
		Spec: api.K8ssandraClusterSpec{
			Cassandra: &api.CassandraClusterTemplate{
				DatacenterOptions: api.DatacenterOptions{
					ServerVersion: "3.11.14",
					ManagementApiAuth: &cassdcapi.ManagementApiAuthConfig{
						Manual: &cassdcapi.ManagementApiAuthManualConfig{
							ClientSecretName: "test-client-secret",
						},
					},
				},
				Datacenters: []api.CassandraDatacenterTemplate{
					{
						Meta: api.EmbeddedObjectMeta{
							Name: "dc1",
						},
						K8sContext: "k8sCtx0",
						Size:       3,
						DatacenterOptions: api.DatacenterOptions{
							ServerVersion: "3.11.14",
						},
					},
				},
			},
			Medusa: &medusaapi.MedusaClusterTemplate{
				StorageProperties: medusaapi.Storage{
					StorageProvider: "s3",
					StorageSecretRef: corev1.LocalObjectReference{
						Name: "secret",
					},
					BucketName:               "bucket",
					MaxBackupAge:             10,
					MaxBackupCount:           20,
					ApiProfile:               "default",
					TransferMaxBandwidth:     "100MB/s",
					ConcurrentTransfers:      2,
					MultiPartUploadThreshold: 204857600,
					MultiPartChunkSize:       10485760,
					Host:                     "192.168.0.1",
					Region:                   "us-east-1",
					Port:                     9001,
					Secure:                   true,
					SslVerify:                true,
					BackupGracePeriodInDays:  7,
				},
				CassandraUserSecretRef: corev1.LocalObjectReference{
					Name: "test-superuser",
				},
			},
		},
	}

	assert := assert.New(t)
	dcConfig := cassandra.Coalesce(kc.CassClusterName(), kc.Spec.Cassandra.DeepCopy(), kc.Spec.Cassandra.Datacenters[0].DeepCopy())
	medusaIni := CreateMedusaIni(kc, dcConfig)

	assert.Contains(medusaIni, "storage_provider = s3")
	assert.Contains(medusaIni, "bucket_name = bucket")
	assert.Contains(medusaIni, "prefix = demo")
	assert.Contains(medusaIni, "max_backup_age = 10")
	assert.Contains(medusaIni, "max_backup_count = 20")
	assert.Contains(medusaIni, "api_profile = default")
	assert.Contains(medusaIni, "transfer_max_bandwidth = 100MB/s")
	assert.Contains(medusaIni, "concurrent_transfers = 2")
	assert.Contains(medusaIni, "multi_part_upload_threshold = 204857600")
	assert.Contains(medusaIni, "multipart_chunksize = 10485760")
	assert.Contains(medusaIni, "host = 192.168.0.1")
	assert.Contains(medusaIni, "region = us-east-1")
	assert.Contains(medusaIni, "port = 9001")
	assert.Contains(medusaIni, "secure = True")
	assert.Contains(medusaIni, "ssl_verify = True")
	assert.Contains(medusaIni, "backup_grace_period_in_days = 7")
	assert.Contains(medusaIni, "ca_cert = /etc/encryption/mgmt/ca.crt")
	assert.Contains(medusaIni, "tls_cert = /etc/encryption/mgmt/tls.crt")
	assert.Contains(medusaIni, "tls_key = /etc/encryption/mgmt/tls.key")
	assert.Contains(medusaIni, "cassandra_url = https://127.0.0.1:8080/api/v0/ops/node/snapshots")

	assert.NotContains(medusaIni, "\t")
}

func testMedusaIniSecuredDcLevelSetting(t *testing.T) {
	kc := &api.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "demo",
		},
		Spec: api.K8ssandraClusterSpec{
			Cassandra: &api.CassandraClusterTemplate{
				DatacenterOptions: api.DatacenterOptions{
					ServerVersion: "3.11.14",
				},
				Datacenters: []api.CassandraDatacenterTemplate{
					{
						Meta: api.EmbeddedObjectMeta{
							Name: "dc1",
						},
						K8sContext: "k8sCtx0",
						Size:       3,
						DatacenterOptions: api.DatacenterOptions{
							ManagementApiAuth: &cassdcapi.ManagementApiAuthConfig{
								Manual: &cassdcapi.ManagementApiAuthManualConfig{
									ClientSecretName: "test-client-secret",
								},
							},
							ServerVersion: "3.11.14",
						},
					},
				},
			},
			Medusa: &medusaapi.MedusaClusterTemplate{
				StorageProperties: medusaapi.Storage{
					StorageProvider: "s3",
					StorageSecretRef: corev1.LocalObjectReference{
						Name: "secret",
					},
					BucketName:               "bucket",
					MaxBackupAge:             10,
					MaxBackupCount:           20,
					ApiProfile:               "default",
					TransferMaxBandwidth:     "100MB/s",
					ConcurrentTransfers:      2,
					MultiPartUploadThreshold: 204857600,
					Host:                     "192.168.0.1",
					Region:                   "us-east-1",
					Port:                     9001,
					Secure:                   true,
					SslVerify:                true,
					BackupGracePeriodInDays:  7,
				},
				CassandraUserSecretRef: corev1.LocalObjectReference{
					Name: "test-superuser",
				},
			},
		},
	}

	assert := assert.New(t)
	dcConfig := cassandra.Coalesce(kc.CassClusterName(), kc.Spec.Cassandra.DeepCopy(), kc.Spec.Cassandra.Datacenters[0].DeepCopy())
	medusaIni := CreateMedusaIni(kc, dcConfig)

	assert.Contains(medusaIni, "ca_cert = /etc/encryption/mgmt/ca.crt")
	assert.Contains(medusaIni, "tls_cert = /etc/encryption/mgmt/tls.crt")
	assert.Contains(medusaIni, "tls_key = /etc/encryption/mgmt/tls.key")
	assert.Contains(medusaIni, "cassandra_url = https://127.0.0.1:8080/api/v0/ops/node/snapshots")
}

func testMedusaIniUnsecured(t *testing.T) {
	kc := &api.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "demo",
		},
		Spec: api.K8ssandraClusterSpec{
			Cassandra: &api.CassandraClusterTemplate{
				DatacenterOptions: api.DatacenterOptions{
					ServerVersion: "3.11.14",
				},
				Datacenters: []api.CassandraDatacenterTemplate{
					{
						Meta: api.EmbeddedObjectMeta{
							Name: "dc1",
						},
						K8sContext: "k8sCtx0",
						Size:       3,
						DatacenterOptions: api.DatacenterOptions{
							ServerVersion: "3.11.14",
						},
					},
				},
			},
			Medusa: &medusaapi.MedusaClusterTemplate{
				StorageProperties: medusaapi.Storage{
					StorageProvider: "s3",
					StorageSecretRef: corev1.LocalObjectReference{
						Name: "secret",
					},
					BucketName:               "bucket",
					MaxBackupAge:             10,
					MaxBackupCount:           20,
					ApiProfile:               "default",
					TransferMaxBandwidth:     "100MB/s",
					ConcurrentTransfers:      2,
					MultiPartUploadThreshold: 204857600,
					MultiPartChunkSize:       10485760,
					Host:                     "192.168.0.1",
					Region:                   "us-east-1",
					Port:                     9001,
					Secure:                   true,
					BackupGracePeriodInDays:  7,
				},
				CassandraUserSecretRef: corev1.LocalObjectReference{
					Name: "test-superuser",
				},
			},
		},
	}

	dcConfig := cassandra.Coalesce(kc.CassClusterName(), kc.Spec.Cassandra.DeepCopy(), kc.Spec.Cassandra.Datacenters[0].DeepCopy())
	medusaIni := CreateMedusaIni(kc, dcConfig)

	assert.Contains(t, medusaIni, "storage_provider = s3")
	assert.Contains(t, medusaIni, "bucket_name = bucket")
	assert.Contains(t, medusaIni, "prefix = demo")
	assert.Contains(t, medusaIni, "max_backup_age = 10")
	assert.Contains(t, medusaIni, "max_backup_count = 20")
	assert.Contains(t, medusaIni, "api_profile = default")
	assert.Contains(t, medusaIni, "transfer_max_bandwidth = 100MB/s")
	assert.Contains(t, medusaIni, "concurrent_transfers = 2")
	assert.Contains(t, medusaIni, "multi_part_upload_threshold = 204857600")
	assert.Contains(t, medusaIni, "multipart_chunksize = 10485760")
	assert.Contains(t, medusaIni, "host = 192.168.0.1")
	assert.Contains(t, medusaIni, "region = us-east-1")
	assert.Contains(t, medusaIni, "port = 9001")
	assert.Contains(t, medusaIni, "secure = True")
	assert.Contains(t, medusaIni, "ssl_verify = False")
	assert.Contains(t, medusaIni, "backup_grace_period_in_days = 7")
}

func testMedusaIniMissingOptionalSettings(t *testing.T) {
	kc := &api.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{
			Namespace: "test",
			Name:      "demo",
		},
		Spec: api.K8ssandraClusterSpec{
			Cassandra: &api.CassandraClusterTemplate{
				DatacenterOptions: api.DatacenterOptions{
					ServerVersion: "3.11.14",
				},
				Datacenters: []api.CassandraDatacenterTemplate{
					{
						Meta: api.EmbeddedObjectMeta{
							Name: "dc1",
						},
						K8sContext: "k8sCtx0",
						Size:       3,
						DatacenterOptions: api.DatacenterOptions{
							ServerVersion: "3.11.14",
						},
					},
				},
			},
			Medusa: &medusaapi.MedusaClusterTemplate{
				StorageProperties: medusaapi.Storage{
					StorageProvider: "s3",
					StorageSecretRef: corev1.LocalObjectReference{
						Name: "secret",
					},
					BucketName: "bucket",
				},
				CassandraUserSecretRef: corev1.LocalObjectReference{
					Name: "test-superuser",
				},
			},
		},
	}

	dcConfig := cassandra.Coalesce(kc.CassClusterName(), kc.Spec.Cassandra.DeepCopy(), kc.Spec.Cassandra.Datacenters[0].DeepCopy())
	medusaIni := CreateMedusaIni(kc, dcConfig)

	assert.Contains(t, medusaIni, "storage_provider = s3")
	assert.Contains(t, medusaIni, "bucket_name = bucket")
	assert.Contains(t, medusaIni, "prefix = demo")
	assert.Contains(t, medusaIni, "max_backup_age = 0")
	assert.Contains(t, medusaIni, "max_backup_count = 0")
	assert.NotContains(t, medusaIni, "api_profile =")
	assert.NotContains(t, medusaIni, "transfer_max_bandwidth =")
	assert.Contains(t, medusaIni, "concurrent_transfers = 1")
	assert.NotContains(t, medusaIni, "multi_part_upload_threshold =")
	assert.NotContains(t, medusaIni, "multipart_chunksize =")
	assert.NotContains(t, medusaIni, "host =")
	assert.NotContains(t, medusaIni, "region =")
	// No storage or gRPC port line; prometheus_port in [monitoring] is always rendered.
	assert.NotRegexp(t, `(?m)^\s*port =`, medusaIni)
	assert.Contains(t, medusaIni, "secure = False")
	assert.NotContains(t, medusaIni, "backup_grace_period_in_days =")
}

func TestInitContainerDefaultResources(t *testing.T) {
	medusaSpec := &medusaapi.MedusaClusterTemplate{
		StorageProperties: medusaapi.Storage{
			StorageProvider: "s3",
			StorageSecretRef: corev1.LocalObjectReference{
				Name: "secret",
			},
			BucketName: "bucket",
		},
		CassandraUserSecretRef: corev1.LocalObjectReference{
			Name: "test-superuser",
		},
	}

	dcConfig := cassandra.DatacenterConfig{}

	logger := logr.New(logr.Discard().GetSink())

	medusaContainer, err := CreateMedusaMainContainer(&dcConfig, medusaSpec, false, "test", logger, getTestImageRegistry(t))
	medusaPort, found := cassandra.FindPort(medusaContainer, "grpc")
	assert.True(t, found, "Couldn't find medusa grpc port")
	assert.Equal(t, int32(50051), medusaPort, "expected medusa grpc port to NOT be set")

	assert.NoError(t, err)
	UpdateMedusaInitContainer(&dcConfig, medusaSpec, false, "test", logger, getTestImageRegistry(t))
	UpdateMedusaMainContainer(&dcConfig, medusaContainer)

	assert.Equal(t, 1, len(dcConfig.PodTemplateSpec.Spec.Containers))
	assert.Equal(t, 2, len(dcConfig.PodTemplateSpec.Spec.InitContainers))

	// Init container resources
	medusaInitContainerIndex, found := cassandra.FindInitContainer(&dcConfig.PodTemplateSpec, "medusa-restore")
	assert.True(t, found, "Couldn't find medusa-restore init container")
	medusaContainerIndex, found := cassandra.FindContainer(&dcConfig.PodTemplateSpec, "medusa")
	assert.True(t, found, "Couldn't find medusa container")

	assert.Equal(t, resource.MustParse(InitContainerMemRequest), *dcConfig.PodTemplateSpec.Spec.InitContainers[medusaInitContainerIndex].Resources.Requests.Memory(), "expected init container memory request to be set")
	assert.Equal(t, resource.MustParse(InitContainerCpuRequest), *dcConfig.PodTemplateSpec.Spec.InitContainers[medusaInitContainerIndex].Resources.Requests.Cpu(), "expected init container cpu request to be set")
	assert.Equal(t, resource.MustParse(InitContainerMemLimit), *dcConfig.PodTemplateSpec.Spec.InitContainers[medusaInitContainerIndex].Resources.Limits.Memory(), "expected init container memory limit to be set")

	// Main container resources
	assert.Equal(t, resource.MustParse(MainContainerMemRequest), *dcConfig.PodTemplateSpec.Spec.Containers[0].Resources.Requests.Memory(), "expected main container memory request to be set")
	assert.Equal(t, resource.MustParse(MainContainerCpuRequest), *dcConfig.PodTemplateSpec.Spec.Containers[0].Resources.Requests.Cpu(), "expected main container cpu request to be set")
	assert.Equal(t, resource.MustParse(MainContainerMemLimit), *dcConfig.PodTemplateSpec.Spec.Containers[0].Resources.Limits.Memory(), "expected main container memory limit to be set")

	// Medusa container volumes
	assert.True(t, hasTmpVolume(dcConfig.PodTemplateSpec.Spec.Containers[medusaContainerIndex].VolumeMounts))
	assert.True(t, hasTmpVolume(dcConfig.PodTemplateSpec.Spec.InitContainers[medusaInitContainerIndex].VolumeMounts))
}

func TestMedusaContainersPreserveCustomEnvAndVolumeMounts(t *testing.T) {
	medusaSpec := &medusaapi.MedusaClusterTemplate{
		StorageProperties: medusaapi.Storage{
			StorageProvider: "s3",
			StorageSecretRef: corev1.LocalObjectReference{
				Name: "secret",
			},
			BucketName: "bucket",
		},
		CassandraUserSecretRef: corev1.LocalObjectReference{
			Name: "test-superuser",
		},
	}
	dcConfig := cassandra.DatacenterConfig{
		PodTemplateSpec: corev1.PodTemplateSpec{
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{
					{
						Name: "medusa",
						Env: []corev1.EnvVar{
							{Name: "AWS_CONFIG_FILE", Value: "/home/cassandra/.aws/config"},
							{Name: "MEDUSA_MODE", Value: "CUSTOM"},
						},
						VolumeMounts: []corev1.VolumeMount{
							{Name: "medusa-aws-config", MountPath: "/home/cassandra/.aws"},
						},
					},
				},
				InitContainers: []corev1.Container{
					{
						Name: "medusa-restore",
						Env: []corev1.EnvVar{
							{Name: "AWS_CONFIG_FILE", Value: "/home/cassandra/.aws/config"},
							{Name: "MEDUSA_MODE", Value: "CUSTOM"},
						},
						VolumeMounts: []corev1.VolumeMount{
							{Name: "medusa-aws-config", MountPath: "/home/cassandra/.aws"},
						},
					},
				},
			},
		},
	}

	logger := logr.New(logr.Discard().GetSink())
	medusaContainer, err := CreateMedusaMainContainer(&dcConfig, medusaSpec, false, "test", logger, getTestImageRegistry(t))
	assert.NoError(t, err)
	UpdateMedusaInitContainer(&dcConfig, medusaSpec, false, "test", logger, getTestImageRegistry(t))
	UpdateMedusaMainContainer(&dcConfig, medusaContainer)

	medusaContainerIndex, found := cassandra.FindContainer(&dcConfig.PodTemplateSpec, "medusa")
	assert.True(t, found, "Couldn't find medusa container")
	medusaInitContainerIndex, found := cassandra.FindInitContainer(&dcConfig.PodTemplateSpec, "medusa-restore")
	assert.True(t, found, "Couldn't find medusa-restore init container")

	mainContainer := dcConfig.PodTemplateSpec.Spec.Containers[medusaContainerIndex]
	restoreContainer := dcConfig.PodTemplateSpec.Spec.InitContainers[medusaInitContainerIndex]

	assert.True(t, hasEnvVarWithValue(mainContainer.Env, "AWS_CONFIG_FILE", "/home/cassandra/.aws/config"))
	assert.True(t, hasEnvVarWithValue(restoreContainer.Env, "AWS_CONFIG_FILE", "/home/cassandra/.aws/config"))
	assert.True(t, hasEnvVarWithValue(mainContainer.Env, "MEDUSA_MODE", "GRPC"))
	assert.True(t, hasEnvVarWithValue(restoreContainer.Env, "MEDUSA_MODE", "RESTORE"))
	assert.False(t, hasEnvVarWithValue(mainContainer.Env, "MEDUSA_MODE", "CUSTOM"))
	assert.False(t, hasEnvVarWithValue(restoreContainer.Env, "MEDUSA_MODE", "CUSTOM"))

	assert.True(t, hasVolumeMount(mainContainer.VolumeMounts, "medusa-aws-config", "/home/cassandra/.aws"))
	assert.True(t, hasVolumeMount(restoreContainer.VolumeMounts, "medusa-aws-config", "/home/cassandra/.aws"))
	assert.True(t, hasTmpVolume(mainContainer.VolumeMounts))
	assert.True(t, hasTmpVolume(restoreContainer.VolumeMounts))
}

func hasTmpVolume(volumeMounts []corev1.VolumeMount) bool {
	for _, vm := range volumeMounts {
		if vm.Name == "medusa-tmp" {
			return true
		}
	}
	return false
}

func hasVolumeMount(volumeMounts []corev1.VolumeMount, name, mountPath string) bool {
	for _, vm := range volumeMounts {
		if vm.Name == name && vm.MountPath == mountPath {
			return true
		}
	}
	return false
}

func hasEnvVarWithValue(envVars []corev1.EnvVar, name, value string) bool {
	for _, envVar := range envVars {
		if envVar.Name == name && envVar.Value == value {
			return true
		}
	}
	return false
}

func TestInitContainerCustomResources(t *testing.T) {
	medusaSpec := &medusaapi.MedusaClusterTemplate{
		StorageProperties: medusaapi.Storage{
			StorageProvider: "s3",
			StorageSecretRef: corev1.LocalObjectReference{
				Name: "secret",
			},
			BucketName: "bucket",
		},
		ServiceProperties: medusaapi.Service{
			GrpcPort: 55055,
		},
		CassandraUserSecretRef: corev1.LocalObjectReference{
			Name: "test-superuser",
		},
		InitContainerResources: &corev1.ResourceRequirements{
			Requests: corev1.ResourceList{
				corev1.ResourceMemory: resource.MustParse("10Gi"),
				corev1.ResourceCPU:    resource.MustParse("10"),
			},
			Limits: corev1.ResourceList{
				corev1.ResourceMemory: resource.MustParse("20Gi"),
				corev1.ResourceCPU:    resource.MustParse("20"),
			},
		},
		Resources: &corev1.ResourceRequirements{
			Requests: corev1.ResourceList{
				corev1.ResourceMemory: resource.MustParse("30Gi"),
				corev1.ResourceCPU:    resource.MustParse("30"),
			},
			Limits: corev1.ResourceList{
				corev1.ResourceMemory: resource.MustParse("40Gi"),
				corev1.ResourceCPU:    resource.MustParse("40"),
			},
		},
	}

	dcConfig := cassandra.DatacenterConfig{}

	logger := logr.New(logr.Discard().GetSink())

	medusaContainer, err := CreateMedusaMainContainer(&dcConfig, medusaSpec, false, "test", logger, getTestImageRegistry(t))
	assert.NoError(t, err)

	medusaPort, found := cassandra.FindPort(medusaContainer, "grpc")
	assert.True(t, found, "Couldn't find medusa grpc port")
	assert.Equal(t, int32(55055), medusaPort, "expected medusa grpc port to be set")

	UpdateMedusaInitContainer(&dcConfig, medusaSpec, false, "test", logger, getTestImageRegistry(t))
	UpdateMedusaMainContainer(&dcConfig, medusaContainer)

	assert.Equal(t, 1, len(dcConfig.PodTemplateSpec.Spec.Containers))
	assert.Equal(t, 2, len(dcConfig.PodTemplateSpec.Spec.InitContainers))
	// Init container resources
	medusaInitContainerIndex, found := cassandra.FindInitContainer(&dcConfig.PodTemplateSpec, "medusa-restore")
	assert.True(t, found, "Couldn't find medusa-restore init container")

	assert.Equal(t, resource.MustParse("10Gi"), *dcConfig.PodTemplateSpec.Spec.InitContainers[medusaInitContainerIndex].Resources.Requests.Memory(), "expected init container memory request to be set")
	assert.Equal(t, resource.MustParse("10"), *dcConfig.PodTemplateSpec.Spec.InitContainers[medusaInitContainerIndex].Resources.Requests.Cpu(), "expected init container cpu request to be set")
	assert.Equal(t, resource.MustParse("20Gi"), *dcConfig.PodTemplateSpec.Spec.InitContainers[medusaInitContainerIndex].Resources.Limits.Memory(), "expected init container memory limit to be set")
	assert.Equal(t, resource.MustParse("20"), *dcConfig.PodTemplateSpec.Spec.InitContainers[medusaInitContainerIndex].Resources.Limits.Cpu(), "expected init container cpu limit to be set")

	// Main container resources
	assert.Equal(t, resource.MustParse("30Gi"), *dcConfig.PodTemplateSpec.Spec.Containers[0].Resources.Requests.Memory(), "expected main container memory request to be set")
	assert.Equal(t, resource.MustParse("30"), *dcConfig.PodTemplateSpec.Spec.Containers[0].Resources.Requests.Cpu(), "expected main container cpu request to be set")
	assert.Equal(t, resource.MustParse("40Gi"), *dcConfig.PodTemplateSpec.Spec.Containers[0].Resources.Limits.Memory(), "expected main container memory limit to be set")
	assert.Equal(t, resource.MustParse("40"), *dcConfig.PodTemplateSpec.Spec.Containers[0].Resources.Limits.Cpu(), "expected main container cpu limit to be set")
}

func TestExternalSecretsFlag(t *testing.T) {
	medusaSpec := &medusaapi.MedusaClusterTemplate{
		StorageProperties: medusaapi.Storage{
			StorageProvider: "s3",
			StorageSecretRef: corev1.LocalObjectReference{
				Name: "secret",
			},
			BucketName: "bucket",
		},
		CassandraUserSecretRef: corev1.LocalObjectReference{
			Name: "test-superuser",
		},
	}

	dcConfig := cassandra.DatacenterConfig{}

	logger := logr.New(logr.Discard().GetSink())

	medusaContainer, err := CreateMedusaMainContainer(&dcConfig, medusaSpec, true, "test", logger, getTestImageRegistry(t))
	assert.NoError(t, err)
	UpdateMedusaInitContainer(&dcConfig, medusaSpec, true, "test", logger, getTestImageRegistry(t))
	UpdateMedusaMainContainer(&dcConfig, medusaContainer)

	medusaInitContainerIndex, found := cassandra.FindInitContainer(&dcConfig.PodTemplateSpec, "medusa-restore")
	assert.True(t, found, "Couldn't find medusa-restore init container")

	assert.Equal(t, 3, len(dcConfig.PodTemplateSpec.Spec.Containers[0].Env))
	assert.Equal(t, "MEDUSA_MODE", dcConfig.PodTemplateSpec.Spec.Containers[0].Env[0].Name)
	assert.Equal(t, "MEDUSA_TMP_DIR", dcConfig.PodTemplateSpec.Spec.Containers[0].Env[1].Name)
	assert.Equal(t, "POD_NAME", dcConfig.PodTemplateSpec.Spec.Containers[0].Env[2].Name)

	assert.Equal(t, 3, len(dcConfig.PodTemplateSpec.Spec.InitContainers[medusaInitContainerIndex].Env))
	assert.Equal(t, "MEDUSA_MODE", dcConfig.PodTemplateSpec.Spec.InitContainers[medusaInitContainerIndex].Env[0].Name)
	assert.Equal(t, "MEDUSA_TMP_DIR", dcConfig.PodTemplateSpec.Spec.InitContainers[medusaInitContainerIndex].Env[1].Name)
	assert.Equal(t, "POD_NAME", dcConfig.PodTemplateSpec.Spec.InitContainers[medusaInitContainerIndex].Env[2].Name)
}

func TestGenerateMedusaProbe(t *testing.T) {
	customProbeSettings := &corev1.Probe{
		InitialDelaySeconds: 100,
		TimeoutSeconds:      200,
		PeriodSeconds:       300,
		SuccessThreshold:    400,
		FailureThreshold:    500,
	}

	customProbe, err := generateMedusaProbe(customProbeSettings, 55055, nil)
	assert.NoError(t, err)
	assert.Equal(t, int32(100), customProbe.InitialDelaySeconds)
	assert.Equal(t, int32(200), customProbe.TimeoutSeconds)
	assert.Equal(t, int32(300), customProbe.PeriodSeconds)
	assert.Equal(t, int32(400), customProbe.SuccessThreshold)
	assert.Equal(t, int32(500), customProbe.FailureThreshold)
	assert.Contains(t, customProbe.Exec.Command[1], "55055")

	defaultProbe, err := generateMedusaProbe(nil, 55155, nil)
	assert.NoError(t, err)
	assert.Equal(t, int32(DefaultProbeInitialDelay), defaultProbe.InitialDelaySeconds)
	assert.Equal(t, int32(DefaultProbeTimeout), defaultProbe.TimeoutSeconds)
	assert.Equal(t, int32(DefaultProbePeriod), defaultProbe.PeriodSeconds)
	assert.Equal(t, int32(DefaultProbeSuccessThreshold), defaultProbe.SuccessThreshold)
	assert.Equal(t, int32(DefaultProbeFailureThreshold), defaultProbe.FailureThreshold)
	assert.Contains(t, defaultProbe.Exec.Command[1], "55155")

	// Test that changing the probe handler is rejected
	rejectedProbe := &corev1.Probe{
		InitialDelaySeconds: 100,
		TimeoutSeconds:      200,
		PeriodSeconds:       300,
		SuccessThreshold:    400,
		FailureThreshold:    500,
		ProbeHandler: corev1.ProbeHandler{
			HTTPGet: &corev1.HTTPGetAction{
				Path: "/health",
			},
		},
	}
	probe, err := generateMedusaProbe(rejectedProbe, 55055, nil)
	assert.Error(t, err)
	assert.Nil(t, probe)

	// Test that TLS flags are added when encryption is configured
	encryption := &medusaapi.GRPCEncryption{
		ClientSecretName: "medusa-client-cert",
		ServerSecretName: "medusa-server-cert",
	}
	tlsProbe, err := generateMedusaProbe(nil, 55255, encryption)
	assert.NoError(t, err)
	assert.Equal(t, int32(DefaultProbeInitialDelay), tlsProbe.InitialDelaySeconds)
	assert.Contains(t, tlsProbe.Exec.Command[1], "55255")
	assert.Contains(t, tlsProbe.Exec.Command, "--tls")
	assert.Contains(t, tlsProbe.Exec.Command, "--tls-ca-cert=/etc/certificates/grpc-server-certs/ca.crt")
	assert.Contains(t, tlsProbe.Exec.Command, "--tls-client-cert=/etc/certificates/grpc-server-certs/tls.crt")
	assert.Contains(t, tlsProbe.Exec.Command, "--tls-client-key=/etc/certificates/grpc-server-certs/tls.key")
}

var (
	regOnce           sync.Once
	imageRegistryTest cassimages.ImageRegistry
)

func getTestImageRegistry(t testing.TB) cassimages.ImageRegistry {
	regOnce.Do(func() {
		p := filepath.Clean("../../test/testdata/imageconfig/image_config_test.yaml")
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("failed reading test image config: %v", err)
		}
		r, err := cassimages.NewImageRegistryV2(data)
		if err != nil {
			t.Fatalf("failed parsing test image config: %v", err)
		}
		imageRegistryTest = r
	})
	return imageRegistryTest
}

func pitrTestCluster(pitr *medusaapi.PitrConfig) *api.K8ssandraCluster {
	return &api.K8ssandraCluster{
		ObjectMeta: metav1.ObjectMeta{Namespace: "test", Name: "demo"},
		Spec: api.K8ssandraClusterSpec{
			Cassandra: &api.CassandraClusterTemplate{
				Datacenters: []api.CassandraDatacenterTemplate{{
					Meta:       api.EmbeddedObjectMeta{Name: "dc1"},
					K8sContext: "k8sCtx0",
					Size:       3,
				}},
			},
			Medusa: &medusaapi.MedusaClusterTemplate{
				StorageProperties: medusaapi.Storage{StorageProvider: "s3", BucketName: "bucket"},
				Pitr:              pitr,
			},
		},
	}
}

func TestMedusaIniPitr(t *testing.T) {
	interval := 30
	render := func(pitr *medusaapi.PitrConfig) string {
		kc := pitrTestCluster(pitr)
		return CreateMedusaIni(kc, cassandra.Coalesce(kc.CassClusterName(), kc.Spec.Cassandra.DeepCopy(), kc.Spec.Cassandra.Datacenters[0].DeepCopy()))
	}

	t.Run("Enabled", func(t *testing.T) {
		ini := render(&medusaapi.PitrConfig{Enabled: true, ArchiveIntervalSeconds: &interval, SpoolDir: "/spool"})
		assert.Contains(t, ini, "[pitr]\n    enabled = true\n    commitlog_archive_interval_seconds = 30\n    commitlog_spool_dir = /spool\n")
		pitrAt, loggingAt, k8sAt, urlAt := strings.Index(ini, "[pitr]"), strings.Index(ini, "[logging]"), strings.Index(ini, "[kubernetes]"), strings.Index(ini, "cassandra_url")
		assert.Less(t, pitrAt, loggingAt)
		assert.Less(t, k8sAt, urlAt)
	})
	t.Run("EnabledWithoutOptionals", func(t *testing.T) {
		ini := render(&medusaapi.PitrConfig{Enabled: true})
		assert.Contains(t, ini, "[pitr]\n    enabled = true\n\n    [logging]")
		assert.NotContains(t, ini, "commitlog_archive_interval_seconds")
		assert.NotContains(t, ini, "commitlog_spool_dir")
	})
	t.Run("Nil", func(t *testing.T) {
		assert.NotContains(t, render(nil), "[pitr]")
	})
	t.Run("Disabled", func(t *testing.T) {
		assert.NotContains(t, render(&medusaapi.PitrConfig{Enabled: false, ArchiveIntervalSeconds: &interval}), "[pitr]")
	})
}

func TestPitrHashAnnotation(t *testing.T) {
	logger := logr.New(logr.Discard().GetSink())
	interval := 30
	otherInterval := 60
	update := func(pitr *medusaapi.PitrConfig, dcConfig *cassandra.DatacenterConfig) map[string]string {
		spec := pitrTestCluster(pitr).Spec.Medusa
		UpdateMedusaInitContainer(dcConfig, spec, false, "test", logger, getTestImageRegistry(t))
		return dcConfig.PodTemplateSpec.Annotations
	}
	hash := func(pitr *medusaapi.PitrConfig) string {
		return update(pitr, &cassandra.DatacenterConfig{})[MedusaPitrHashAnnotation]
	}

	t.Run("NilSetsNoAnnotation", func(t *testing.T) {
		assert.NotContains(t, update(nil, &cassandra.DatacenterConfig{}), MedusaPitrHashAnnotation)
	})
	t.Run("NilKeepsOtherAnnotations", func(t *testing.T) {
		dcConfig := &cassandra.DatacenterConfig{}
		dcConfig.PodTemplateSpec.Annotations = map[string]string{"a": "b"}
		assert.Equal(t, map[string]string{"a": "b"}, update(nil, dcConfig))
	})
	t.Run("DisabledSetsAnnotation", func(t *testing.T) {
		assert.NotEmpty(t, hash(&medusaapi.PitrConfig{Enabled: false}))
	})
	t.Run("SameValueSameHash", func(t *testing.T) {
		assert.Equal(t, hash(&medusaapi.PitrConfig{Enabled: true, ArchiveIntervalSeconds: &interval}), hash(&medusaapi.PitrConfig{Enabled: true, ArchiveIntervalSeconds: &interval}))
	})
	t.Run("ChangedIntervalChangesHash", func(t *testing.T) {
		assert.NotEqual(t, hash(&medusaapi.PitrConfig{Enabled: true, ArchiveIntervalSeconds: &interval}), hash(&medusaapi.PitrConfig{Enabled: true, ArchiveIntervalSeconds: &otherInterval}))
	})
	t.Run("DoesNotMutateSharedMap", func(t *testing.T) {
		shared := map[string]string{"a": "b"}
		dcConfig := &cassandra.DatacenterConfig{}
		dcConfig.PodTemplateSpec.Annotations = shared
		update(&medusaapi.PitrConfig{Enabled: true}, dcConfig)
		assert.Equal(t, map[string]string{"a": "b"}, shared)
	})
}

func TestMedusaIniMetrics(t *testing.T) {
	render := func(service medusaapi.Service) string {
		kc := pitrTestCluster(nil)
		kc.Spec.Medusa.ServiceProperties = service
		return CreateMedusaIni(kc, cassandra.Coalesce(kc.CassClusterName(), kc.Spec.Cassandra.DeepCopy(), kc.Spec.Cassandra.Datacenters[0].DeepCopy()))
	}
	encryption := &medusaapi.GRPCEncryption{ServerSecretName: "server-certs", ClientSecretName: "client-certs"}

	t.Run("Default", func(t *testing.T) {
		ini := render(medusaapi.Service{})
		assert.Contains(t, ini, "[monitoring]\n    prometheus_port = 9500\n\n    [logging]")
		assert.Less(t, strings.Index(ini, "[grpc]"), strings.Index(ini, "[monitoring]"))
		assert.NotContains(t, ini, "\t")
	})
	t.Run("CustomPort", func(t *testing.T) {
		assert.Contains(t, render(medusaapi.Service{MetricsPort: 9600}), "[monitoring]\n    prometheus_port = 9600\n")
	})
	t.Run("TLS", func(t *testing.T) {
		assert.Contains(t, render(medusaapi.Service{MetricsTLS: true, Encryption: encryption}), "[monitoring]\n    prometheus_port = 9500\n"+
			"    prometheus_tls_cert = /etc/certificates/grpc-server-certs/tls.crt\n"+
			"    prometheus_tls_key = /etc/certificates/grpc-server-certs/tls.key\n"+
			"    prometheus_ca_cert = /etc/certificates/grpc-server-certs/ca.crt\n")
	})
	t.Run("EncryptionWithoutMetricsTLS", func(t *testing.T) {
		assert.NotContains(t, render(medusaapi.Service{Encryption: encryption}), "prometheus_tls")
	})
	t.Run("MetricsTLSWithoutEncryption", func(t *testing.T) {
		assert.NotContains(t, render(medusaapi.Service{MetricsTLS: true}), "prometheus_tls")
	})
	t.Run("MetricsTLSWithOneSecret", func(t *testing.T) {
		assert.NotContains(t, render(medusaapi.Service{MetricsTLS: true, Encryption: &medusaapi.GRPCEncryption{ServerSecretName: "server-certs"}}), "prometheus_tls")
		assert.NotContains(t, render(medusaapi.Service{MetricsTLS: true, Encryption: &medusaapi.GRPCEncryption{ClientSecretName: "client-certs"}}), "prometheus_tls")
	})
	t.Run("WithPitr", func(t *testing.T) {
		kc := pitrTestCluster(&medusaapi.PitrConfig{Enabled: true})
		ini := CreateMedusaIni(kc, cassandra.Coalesce(kc.CassClusterName(), kc.Spec.Cassandra.DeepCopy(), kc.Spec.Cassandra.Datacenters[0].DeepCopy()))
		assert.Contains(t, ini, "[monitoring]\n    prometheus_port = 9500\n\n    [pitr]")
	})
}

func TestMedusaMainContainerMetricsPort(t *testing.T) {
	logger := logr.New(logr.Discard().GetSink())
	port := func(service medusaapi.Service) int32 {
		spec := pitrTestCluster(nil).Spec.Medusa
		spec.ServiceProperties = service
		container, err := CreateMedusaMainContainer(&cassandra.DatacenterConfig{}, spec, false, "test", logger, getTestImageRegistry(t))
		assert.NoError(t, err)
		p, found := cassandra.FindPort(container, "metrics")
		assert.True(t, found)
		return p
	}
	assert.Equal(t, int32(medusaapi.DefaultMetricsPort), port(medusaapi.Service{}))
	assert.Equal(t, int32(9600), port(medusaapi.Service{MetricsPort: 9600}))
}

func TestPitrPreStopHookAndGracePeriod(t *testing.T) {
	logger := logr.New(logr.Discard().GetSink())
	interval := 30

	// buildWithGracePeriod runs the same sequence as controllers/k8ssandra/medusa_reconciler.go:
	// CreateMedusaMainContainer, UpdateMedusaInitContainer, then UpdateMedusaMainContainer.
	// It returns the datacenter config, whose pod template is what ends up in the pods.
	buildWithGracePeriod := func(t *testing.T, pitr *medusaapi.PitrConfig, gracePeriod *int64, containers ...corev1.Container) *cassandra.DatacenterConfig {
		spec := pitrTestCluster(pitr).Spec.Medusa
		dcConfig := &cassandra.DatacenterConfig{}
		dcConfig.PodTemplateSpec.Spec.Containers = containers
		dcConfig.PodTemplateSpec.Spec.TerminationGracePeriodSeconds = gracePeriod
		container, err := CreateMedusaMainContainer(dcConfig, spec, false, "test", logger, getTestImageRegistry(t))
		require.NoError(t, err)
		UpdateMedusaInitContainer(dcConfig, spec, false, "test", logger, getTestImageRegistry(t))
		UpdateMedusaMainContainer(dcConfig, container)
		return dcConfig
	}
	build := func(t *testing.T, pitr *medusaapi.PitrConfig, containers ...corev1.Container) *cassandra.DatacenterConfig {
		return buildWithGracePeriod(t, pitr, nil, containers...)
	}
	// medusaContainer finds the medusa container in the pod template of dcConfig.
	medusaContainer := func(t *testing.T, dcConfig *cassandra.DatacenterConfig) *corev1.Container {
		idx, found := cassandra.FindContainer(&dcConfig.PodTemplateSpec, "medusa")
		require.True(t, found)
		return &dcConfig.PodTemplateSpec.Spec.Containers[idx]
	}
	command := func(port, spool string) []string {
		return []string{"python3", "-c", pitrPreStopScript, port, spool}
	}

	t.Run("EnabledSetsHook", func(t *testing.T) {
		dcConfig := build(t, &medusaapi.PitrConfig{Enabled: true})
		container := medusaContainer(t, dcConfig)
		require.NotNil(t, container.Lifecycle)
		require.NotNil(t, container.Lifecycle.PreStop)
		require.NotNil(t, container.Lifecycle.PreStop.Exec)
		assert.Equal(t, command("8080", "/var/lib/cassandra/commitlog_spool_dir"), container.Lifecycle.PreStop.Exec.Command)
		assert.Equal(t, DefaultPitrSpoolDir, container.Lifecycle.PreStop.Exec.Command[4])
	})
	t.Run("SpoolDir", func(t *testing.T) {
		dcConfig := build(t, &medusaapi.PitrConfig{Enabled: true, SpoolDir: "/x"})
		container := medusaContainer(t, dcConfig)
		require.NotNil(t, container.Lifecycle)
		require.NotNil(t, container.Lifecycle.PreStop)
		require.NotNil(t, container.Lifecycle.PreStop.Exec)
		assert.Equal(t, command("8080", "/x"), container.Lifecycle.PreStop.Exec.Command)
	})
	t.Run("ManagementApiPort", func(t *testing.T) {
		cassandraContainer := corev1.Container{
			Name:  "cassandra",
			Ports: []corev1.ContainerPort{{Name: "mgmt-api-http", ContainerPort: 9999}},
		}
		dcConfig := build(t, &medusaapi.PitrConfig{Enabled: true}, cassandraContainer)
		container := medusaContainer(t, dcConfig)
		require.NotNil(t, container.Lifecycle)
		require.NotNil(t, container.Lifecycle.PreStop)
		require.NotNil(t, container.Lifecycle.PreStop.Exec)
		assert.Equal(t, command("9999", DefaultPitrSpoolDir), container.Lifecycle.PreStop.Exec.Command)
	})
	t.Run("GracePeriodDefaultInterval", func(t *testing.T) {
		dcConfig := build(t, &medusaapi.PitrConfig{Enabled: true})
		require.NotNil(t, dcConfig.PodTemplateSpec.Spec.TerminationGracePeriodSeconds)
		assert.Equal(t, int64(240), *dcConfig.PodTemplateSpec.Spec.TerminationGracePeriodSeconds)
	})
	t.Run("GracePeriodCustomInterval", func(t *testing.T) {
		dcConfig := build(t, &medusaapi.PitrConfig{Enabled: true, ArchiveIntervalSeconds: &interval})
		require.NotNil(t, dcConfig.PodTemplateSpec.Spec.TerminationGracePeriodSeconds)
		assert.Equal(t, int64(180), *dcConfig.PodTemplateSpec.Spec.TerminationGracePeriodSeconds)
	})
	t.Run("NilPitr", func(t *testing.T) {
		dcConfig := build(t, nil)
		assert.Nil(t, medusaContainer(t, dcConfig).Lifecycle)
		assert.Nil(t, dcConfig.PodTemplateSpec.Spec.TerminationGracePeriodSeconds)
	})
	t.Run("DisabledPitr", func(t *testing.T) {
		dcConfig := build(t, &medusaapi.PitrConfig{Enabled: false, ArchiveIntervalSeconds: &interval})
		assert.Nil(t, medusaContainer(t, dcConfig).Lifecycle)
		assert.Nil(t, dcConfig.PodTemplateSpec.Spec.TerminationGracePeriodSeconds)
	})
	t.Run("ExistingLargerGracePeriodIsKept", func(t *testing.T) {
		dcConfig := buildWithGracePeriod(t, &medusaapi.PitrConfig{Enabled: true}, ptr.To(int64(600)))
		require.NotNil(t, dcConfig.PodTemplateSpec.Spec.TerminationGracePeriodSeconds)
		assert.Equal(t, int64(600), *dcConfig.PodTemplateSpec.Spec.TerminationGracePeriodSeconds)
	})
	t.Run("ExistingSmallerGracePeriodIsRaised", func(t *testing.T) {
		dcConfig := buildWithGracePeriod(t, &medusaapi.PitrConfig{Enabled: true}, ptr.To(int64(30)))
		require.NotNil(t, dcConfig.PodTemplateSpec.Spec.TerminationGracePeriodSeconds)
		assert.Equal(t, int64(240), *dcConfig.PodTemplateSpec.Spec.TerminationGracePeriodSeconds)
	})
	t.Run("ExistingGracePeriodKeptWhenPitrDisabled", func(t *testing.T) {
		dcConfig := buildWithGracePeriod(t, &medusaapi.PitrConfig{Enabled: false}, ptr.To(int64(600)))
		require.NotNil(t, dcConfig.PodTemplateSpec.Spec.TerminationGracePeriodSeconds)
		assert.Equal(t, int64(600), *dcConfig.PodTemplateSpec.Spec.TerminationGracePeriodSeconds)
	})
}
