package test

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-logr/zapr"
	"go.uber.org/zap"

	reaperapi "github.com/k8ssandra/k8ssandra-operator/apis/reaper/v1alpha1"
	promapi "github.com/prometheus-operator/prometheus-operator/pkg/apis/monitoring/v1"

	secretswebhook "github.com/k8ssandra/k8ssandra-operator/controllers/secrets-webhook"
	"github.com/k8ssandra/k8ssandra-operator/pkg/clientcache"
	"github.com/k8ssandra/k8ssandra-operator/test/framework"
	"github.com/k8ssandra/k8ssandra-operator/test/kustomize"
	admissionv1 "k8s.io/api/admission/v1"
	"k8s.io/apimachinery/pkg/util/rand"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/cluster"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	cassdcapi "github.com/k8ssandra/cass-operator/apis/cassandra/v1beta1"
	cassctlapi "github.com/k8ssandra/cass-operator/apis/control/v1alpha1"
	configapi "github.com/k8ssandra/k8ssandra-operator/apis/config/v1beta1"
	controlapi "github.com/k8ssandra/k8ssandra-operator/apis/control/v1alpha1"
	api "github.com/k8ssandra/k8ssandra-operator/apis/k8ssandra/v1alpha1"
	medusaapi "github.com/k8ssandra/k8ssandra-operator/apis/medusa/v1alpha1"
	replicationapi "github.com/k8ssandra/k8ssandra-operator/apis/replication/v1alpha1"
)

const (
	clusterProtoName          = "cluster-%d-%s"
	cassOperatorVersion       = "v1.32.0"
	prometheusOperatorVersion = "v0.17.0"
)

type TestEnv struct {
	*envtest.Environment

	TestClient client.Client
}

func (e *TestEnv) Start(ctx context.Context, t *testing.T, initReconcilers func(mgr manager.Manager) error) error {
	// Prevent the metrics listener being created (it binds to 8080 for all testEnvs)

	if err := registerApis(); err != nil {
		return err
	}

	e.Environment = &envtest.Environment{
		CRDDirectoryPaths: []string{
			filepath.Join("..", "..", "build", "crd", "k8ssandra-operator"),
			filepath.Join("..", "..", "build", "crd", "kube-prometheus"),
			filepath.Join("..", "..", "build", "crd", "cass-operator")},
		WebhookInstallOptions: envtest.WebhookInstallOptions{
			Paths: []string{filepath.Join("..", "..", "config", "webhook")},
		},
	}

	cfg, err := e.Environment.Start()
	if err != nil {
		return err
	}

	webhookInstallOptions := &e.WebhookInstallOptions
	whServer := webhook.NewServer(webhook.Options{
		Port:    webhookInstallOptions.LocalServingPort,
		Host:    webhookInstallOptions.LocalServingHost,
		CertDir: webhookInstallOptions.LocalServingCertDir,
		TLSOpts: []func(*tls.Config){func(config *tls.Config) {}},
	})

	k8sManager, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme:         scheme.Scheme,
		WebhookServer:  whServer,
		LeaderElection: false,
		Metrics: server.Options{
			BindAddress: "0",
		},
	})
	if err != nil {
		return err
	}

	if initReconcilers != nil {
		err = initReconcilers(k8sManager)
		if err != nil {
			return err
		}
	}

	e.TestClient, err = client.New(cfg, client.Options{Scheme: scheme.Scheme})
	if err != nil {
		return err
	}

	clientCache := clientcache.New(e.TestClient, e.TestClient, scheme.Scheme)
	if err := api.SetupK8ssandraClusterWebhookWithManager(k8sManager, clientCache); err != nil {
		return err
	}
	secretswebhook.SetupSecretsInjectorWebhook(k8sManager)
	if err = medusaapi.SetupMedusaBackupScheduleWebhookWithManager(k8sManager); err != nil {
		return err
	}
	if err = medusaapi.SetupMedusaRestoreJobWebhookWithManager(k8sManager); err != nil {
		return err
	}
	if err = replicationapi.SetupReplicatedSecretWebhookWithManager(k8sManager, clientCache); err != nil {
		return err
	}

	go func() {
		err = k8sManager.Start(ctx)
		if err != nil {
			t.Errorf("failed to start manager: %s", err)
		}
	}()

	err = waitForWebhookServer(webhookInstallOptions)

	return err
}

func waitForWebhookServer(webhookInstallOptions *envtest.WebhookInstallOptions) error {
	// wait for the webhook server to get ready
	var err error
	dialer := &net.Dialer{Timeout: time.Second}
	addrPort := fmt.Sprintf("%s:%d", webhookInstallOptions.LocalServingHost, webhookInstallOptions.LocalServingPort)
	fmt.Printf("Waiting for webhook server to be ready at %s\n", addrPort)
	for i := 0; i < 10; i++ {
		// This is eventually - it can take a while for this to start
		conn, err := tls.DialWithDialer(dialer, "tcp", addrPort, &tls.Config{InsecureSkipVerify: true})
		if err != nil {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		_ = conn.Close()
		return nil
	}

	return err
}

func (e *TestEnv) Stop(t *testing.T) {
	if e.Environment != nil {
		err := e.Environment.Stop()
		if err != nil {
			t.Errorf("failed to stop test environment: %s", err)
		}
	}
}

type MultiClusterTestEnv struct {
	// Clients is a mapping of cluster (or k8s context) names to Client objects. Note that
	// these are no-cache clients  as they are intended for use by the tests.
	Clients map[string]client.Client

	// testEnvs is a list of the test environments that are created
	testEnvs []*envtest.Environment

	// NumDataPlanes is the number of data planes to create.
	NumDataPlanes int

	BeforeTest func(t *testing.T)

	AfterTest func(t *testing.T)

	controlPlane string
	dataPlanes   []string

	clientCache               *clientcache.ClientCache
	secretReplicationMappings map[string][]configapi.SecretReplicationNamespaceMapping
}

func (e *MultiClusterTestEnv) Start(ctx context.Context, t *testing.T, controlPlaneReconcilers func(mgr manager.Manager, clientCache *clientcache.ClientCache, clusters []cluster.Cluster) error, dataPlaneReconcilers func(mgr manager.Manager, clientCache *clientcache.ClientCache, clusters []cluster.Cluster) error) error {
	// if err := prepareCRDs(); err != nil {
	// 	t.Fatalf("failed to prepare CRDs: %s", err)
	// }

	if err := registerApis(); err != nil {
		return err
	}

	e.Clients = make(map[string]client.Client)
	e.testEnvs = make([]*envtest.Environment, 0)
	e.secretReplicationMappings = make(map[string][]configapi.SecretReplicationNamespaceMapping)
	clustersToCreate := e.NumDataPlanes + 1
	cfgs := make([]*rest.Config, clustersToCreate)
	clusters := make([]cluster.Cluster, 0, clustersToCreate)

	// Create all environments first (each with its own webhook configuration)
	for i := range clustersToCreate {
		clusterName := fmt.Sprintf(clusterProtoName, i, rand.String(6))
		if i == 0 {
			e.controlPlane = clusterName
		} else {
			e.dataPlanes = append(e.dataPlanes, clusterName)
		}

		testEnv := &envtest.Environment{
			CRDDirectoryPaths: []string{
				filepath.Join("..", "..", "build", "crd", "k8ssandra-operator"),
				filepath.Join("..", "..", "build", "crd", "kube-prometheus"),
				filepath.Join("..", "..", "build", "crd", "cass-operator"),
			},
			ErrorIfCRDPathMissing: true,
			WebhookInstallOptions: envtest.WebhookInstallOptions{
				Paths: []string{filepath.Join("..", "..", "config", "webhook")},
			},
		}

		e.testEnvs = append(e.testEnvs, testEnv)

		cfg, err := testEnv.Start()
		if err != nil {
			return err
		}

		testClient, err := client.New(cfg, client.Options{Scheme: scheme.Scheme})
		if err != nil {
			return err
		}

		e.Clients[clusterName] = testClient
		cfgs[i] = cfg

		c, err := cluster.New(cfg, func(o *cluster.Options) {
			o.Scheme = scheme.Scheme
		})
		if err != nil {
			return err
		}
		clusters = append(clusters, c)
	}

	// Create a manager for each environment with its own webhook server
	managers := make([]manager.Manager, 0, clustersToCreate)

	for i, cfg := range cfgs {
		webhookInstallOptions := &e.testEnvs[i].WebhookInstallOptions
		whServer := webhook.NewServer(webhook.Options{
			Port:    webhookInstallOptions.LocalServingPort,
			Host:    webhookInstallOptions.LocalServingHost,
			CertDir: webhookInstallOptions.LocalServingCertDir,
			TLSOpts: []func(*tls.Config){func(config *tls.Config) {}},
		})

		k8sManager, err := ctrl.NewManager(cfg, ctrl.Options{
			Scheme:         scheme.Scheme,
			WebhookServer:  whServer,
			LeaderElection: false,
			Metrics: server.Options{
				BindAddress: "0",
			},
		})
		if err != nil {
			return err
		}

		managers = append(managers, k8sManager)
	}

	// Only the control plane manager gets the clusters and reconcilers
	controlPlaneManager := managers[0]
	for _, c := range clusters {
		if err := controlPlaneManager.Add(c); err != nil {
			return err
		}
	}

	clientCache := clientcache.New(controlPlaneManager.GetClient(), e.Clients[e.controlPlane], scheme.Scheme)
	e.clientCache = clientCache
	for ctxName, cli := range e.Clients {
		clientCache.AddClient(ctxName, cli)
	}

	if controlPlaneReconcilers != nil {
		if err := controlPlaneReconcilers(controlPlaneManager, clientCache, clusters); err != nil {
			return err
		}
	}

	// Setup webhooks on all managers
	for i, mgr := range managers {
		if err := api.SetupK8ssandraClusterWebhookWithManager(mgr, clientCache); err != nil {
			return err
		}
		secretswebhook.SetupSecretsInjectorWebhook(mgr)
		if err := medusaapi.SetupMedusaBackupScheduleWebhookWithManager(mgr); err != nil {
			return err
		}
		if err := medusaapi.SetupMedusaRestoreJobWebhookWithManager(mgr); err != nil {
			return err
		}
		if err := replicationapi.SetupReplicatedSecretWebhookWithManager(mgr, clientCache); err != nil {
			return err
		}

		// Setup reconcilers for data planes if provided
		if i > 0 && dataPlaneReconcilers != nil {
			if err := dataPlaneReconcilers(mgr, clientCache, clusters); err != nil {
				return err
			}
		}
	}

	// Start all managers
	for _, mgr := range managers {
		go func(m manager.Manager) {
			err := m.Start(ctx)
			if err != nil {
				t.Errorf("failed to start manager: %s", err)
			}
		}(mgr)
	}

	// Wait for all webhook servers to be ready
	for _, testEnv := range e.testEnvs {
		err := waitForWebhookServer(&testEnv.WebhookInstallOptions)
		if err != nil {
			return err
		}
	}

	return nil
}

func (e *MultiClusterTestEnv) Stop(t *testing.T) {
	for _, testEnv := range e.testEnvs {
		if err := testEnv.Stop(); err != nil {
			// t.Errorf("failed to stop test environment: %s", err)
			t.Logf("failed to stop test environment: %s", err)
		}
	}
}

func (e *MultiClusterTestEnv) GetControlPlaneEnvTest() *envtest.Environment {
	return e.testEnvs[0]
}

func (e *MultiClusterTestEnv) GetDataPlaneEnvTests() []*envtest.Environment {
	return e.testEnvs[1:]
}

type ControllerTest func(*testing.T, context.Context, *framework.Framework, string)

func (e *MultiClusterTestEnv) ControllerTest(ctx context.Context, test ControllerTest) func(*testing.T) {
	return func(t *testing.T) {
		namespace := "ns-" + framework.CleanupForKubernetes(rand.String(9))

		f := framework.NewFramework(e.Clients[e.controlPlane], e.controlPlane, e.dataPlanes, e.Clients)

		if err := f.CreateNamespace(namespace); err != nil {
			t.Fatalf("failed to create namespace %s: %v", namespace, err)
		}
		for _, contextName := range e.dataPlanes {
			if err := e.AllowSecretReplication(contextName, namespace, namespace); err != nil {
				t.Fatalf("failed to authorize Secret replication for test namespace %s: %v", namespace, err)
			}
		}

		if e.BeforeTest != nil {
			e.BeforeTest(t)
		}

		test(t, ctx, f, namespace)

		if e.AfterTest != nil {
			e.AfterTest(t)
		}
	}
}

func (e *MultiClusterTestEnv) AllowSecretReplication(contextName, sourceNamespace, targetNamespace string) error {
	remoteClient, found := e.Clients[contextName]
	if !found {
		return fmt.Errorf("unknown test context %q", contextName)
	}
	if e.clientCache == nil {
		return fmt.Errorf("test client cache is not initialized")
	}

	mapping := configapi.SecretReplicationNamespaceMapping{
		SourceNamespace: sourceNamespace,
		TargetNamespace: targetNamespace,
	}
	mappings := e.secretReplicationMappings[contextName]
	for _, existing := range mappings {
		if existing == mapping {
			return nil
		}
	}
	mappings = append(mappings, mapping)
	e.secretReplicationMappings[contextName] = mappings
	e.clientCache.AddClientWithSecretReplicationPolicy(contextName, remoteClient, mappings)
	return nil
}

func TestSetup(t *testing.T) context.Context {
	ctx := ctrl.SetupSignalHandler()

	logger, err := zap.NewDevelopment()
	if err != nil {
		t.Fatalf("failed to created logger: %v", err)
	}
	log := zapr.NewLogger(logger)
	logf.SetLogger(log)

	if err := prepareCRDs(); err != nil {
		t.Fatalf("failed to prepare CRDs: %s", err)
	}

	return ctx
}

// prepareCRDs runs kustomize build over the k8ssandra-operator and cass-operator CRDs and
// writes them to the build/crd directory. This only needs to be call once for the whole
// test suite.
func prepareCRDs() error {
	k8ssandraOperatorTargetDir := filepath.Join("..", "..", "build", "crd", "k8ssandra-operator")
	if err := os.MkdirAll(k8ssandraOperatorTargetDir, 0755); err != nil {
		return err
	}

	cassOperatorTargetDir := filepath.Join("..", "..", "build", "crd", "cass-operator")
	if err := os.MkdirAll(cassOperatorTargetDir, 0755); err != nil {
		return err
	}

	promOperatorTargetDir := filepath.Join("..", "..", "build", "crd", "kube-prometheus")
	if err := os.MkdirAll(promOperatorTargetDir, 0755); err != nil {
		return err
	}

	k8ssandraOperatorSrcDir := filepath.Join("..", "..", "config", "crd")

	buf, err := kustomize.BuildDir(k8ssandraOperatorSrcDir)
	if err != nil {
		return err
	}
	k8ssandraOperatorCrdPath := filepath.Join(k8ssandraOperatorTargetDir, "crd.yaml")
	if err = os.WriteFile(k8ssandraOperatorCrdPath, buf.Bytes(), 0644); err != nil {
		return err
	}

	cassOperatorCrd := "github.com/k8ssandra/cass-operator/config/crd?ref=" + cassOperatorVersion
	buf, err = kustomize.BuildUrl(cassOperatorCrd)
	if err != nil {
		return err
	}
	cassOperatorCrdPath := filepath.Join(cassOperatorTargetDir, "crd.yaml")
	if err = os.WriteFile(cassOperatorCrdPath, buf.Bytes(), 0644); err != nil {
		return err
	}

	promOperatorCrd := "https://github.com/prometheus-operator/kube-prometheus?ref=" + prometheusOperatorVersion
	buf, err = kustomize.BuildUrl(promOperatorCrd)
	if err != nil {
		return err
	}
	promOperatorCrdPath := filepath.Join(promOperatorTargetDir, "crd.yaml")
	return os.WriteFile(promOperatorCrdPath, buf.Bytes(), 0644)
}

func registerApis() error {
	if err := api.AddToScheme(scheme.Scheme); err != nil {
		return err
	}

	if err := cassdcapi.AddToScheme(scheme.Scheme); err != nil {
		return err
	}

	if err := cassctlapi.AddToScheme(scheme.Scheme); err != nil {
		return err
	}

	if err := reaperapi.AddToScheme(scheme.Scheme); err != nil {
		return err
	}

	if err := configapi.AddToScheme(scheme.Scheme); err != nil {
		return err
	}

	if err := replicationapi.AddToScheme(scheme.Scheme); err != nil {
		return err
	}

	if err := promapi.AddToScheme(scheme.Scheme); err != nil {
		return err
	}

	if err := medusaapi.AddToScheme(scheme.Scheme); err != nil {
		return err
	}

	if err := controlapi.AddToScheme(scheme.Scheme); err != nil {
		return err
	}

	if err := admissionv1.AddToScheme(scheme.Scheme); err != nil {
		return err
	}

	return nil
}
