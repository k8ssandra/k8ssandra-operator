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

package k8ssandra

import (
	"context"
	"sort"
	"strings"

	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"

	"github.com/go-logr/logr"
	cassdcapi "github.com/k8ssandra/cass-operator/apis/cassandra/v1beta1"
	cassimages "github.com/k8ssandra/cass-operator/pkg/images"
	api "github.com/k8ssandra/k8ssandra-operator/apis/k8ssandra/v1alpha1"
	medusaapi "github.com/k8ssandra/k8ssandra-operator/apis/medusa/v1alpha1"
	reaperapi "github.com/k8ssandra/k8ssandra-operator/apis/reaper/v1alpha1"
	"github.com/k8ssandra/k8ssandra-operator/pkg/cassandra"
	"github.com/k8ssandra/k8ssandra-operator/pkg/clientcache"
	"github.com/k8ssandra/k8ssandra-operator/pkg/config"
	"github.com/k8ssandra/k8ssandra-operator/pkg/labels"
	"github.com/k8ssandra/k8ssandra-operator/pkg/result"
	"github.com/k8ssandra/k8ssandra-operator/pkg/utils"
	"k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/cluster"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"
)

const EncryptionSecretRefIndex = ".spec.cassandra.encryptionSecretRefs"

// indexK8ssandraClusterByMedusaConfigRef registers a field index on K8ssandraCluster so that
// the controller can efficiently query which clusters reference a given MedusaConfiguration.
func indexK8ssandraClusterByMedusaConfigRef(ctx context.Context, mgr ctrl.Manager) error {
	return mgr.GetFieldIndexer().IndexField(
		ctx,
		&api.K8ssandraCluster{},
		MedusaConfigurationRefIndex,
		func(obj client.Object) []string {
			kc := obj.(*api.K8ssandraCluster)
			if kc.Spec.Medusa == nil || kc.Spec.Medusa.MedusaConfigurationRef.Name == "" {
				return nil
			}
			return []string{kc.Spec.Medusa.MedusaConfigurationRef.Name}
		},
	)
}

func indexK8ssandraClusterByEncryptionSecretRef(ctx context.Context, mgr ctrl.Manager) error {
	return mgr.GetFieldIndexer().IndexField(
		ctx,
		&api.K8ssandraCluster{},
		EncryptionSecretRefIndex,
		func(obj client.Object) []string {
			return encryptionSecretReferenceKeys(obj.(*api.K8ssandraCluster))
		},
	)
}

func encryptionSecretReferenceKeys(kc *api.K8ssandraCluster) []string {
	if kc.Spec.Cassandra == nil {
		return nil
	}

	keys := map[string]struct{}{}
	for _, dcTemplate := range kc.Spec.Cassandra.Datacenters {
		dcConfig := cassandra.Coalesce(kc.CassClusterName(), kc.Spec.Cassandra.DeepCopy(), dcTemplate.DeepCopy())
		namespace := utils.FirstNonEmptyString(dcConfig.Meta.Namespace, kc.Namespace)
		for _, name := range dcConfig.ClientEncryptionStores.SecretNames() {
			keys[types.NamespacedName{Namespace: namespace, Name: name}.String()] = struct{}{}
		}
		for _, name := range dcConfig.ServerEncryptionStores.SecretNames() {
			keys[types.NamespacedName{Namespace: namespace, Name: name}.String()] = struct{}{}
		}
	}

	result := make([]string, 0, len(keys))
	for key := range keys {
		result = append(result, key)
	}
	sort.Strings(result)
	return result
}

// K8ssandraClusterReconciler reconciles a K8ssandraCluster object
type K8ssandraClusterReconciler struct {
	*config.ReconcilerConfig
	client.Client
	Scheme        *runtime.Scheme
	ClientCache   *clientcache.ClientCache
	ManagementApi cassandra.ManagementApiFactory
	Recorder      events.EventRecorder
	// ImageRegistry provides access to container image settings loaded from ImageConfig (v1beta2).
	ImageRegistry cassimages.ImageRegistry
}

// +kubebuilder:rbac:groups=k8ssandra.io,namespace="k8ssandra",resources=k8ssandraclusters;clientconfigs,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=config.k8ssandra.io,namespace="k8ssandra",resources=clientconfigs,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=k8ssandra.io,namespace="k8ssandra",resources=k8ssandraclusters/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=k8ssandra.io,namespace="k8ssandra",resources=k8ssandraclusters/finalizers,verbs=update
// +kubebuilder:rbac:groups=cassandra.datastax.com,namespace="k8ssandra",resources=cassandradatacenters,verbs=get;list;watch;create;update;delete;patch
// +kubebuilder:rbac:groups=control.k8ssandra.io,namespace="k8ssandra",resources=cassandratasks,verbs=get;list;watch;create;update;delete;patch
// +kubebuilder:rbac:groups=reaper.k8ssandra.io,namespace="k8ssandra",resources=reapers,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,namespace="k8ssandra",resources=pods;secrets,verbs=get;list;watch
// +kubebuilder:rbac:groups=core,namespace="k8ssandra",resources=services,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=core,namespace="k8ssandra",resources=endpoints;endpoints/restricted,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=discovery.k8s.io,namespace="k8ssandra",resources=endpointslices;endpointslices/restricted,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=monitoring.coreos.com,namespace="k8ssandra",resources=servicemonitors,verbs=get;list;watch;create;update;patch;delete;deletecollection
// +kubebuilder:rbac:groups=core,namespace="k8ssandra",resources=configmaps,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups="",namespace="k8ssandra",resources=events,verbs=create;patch
// +kubebuilder:rbac:groups=batch,namespace="k8ssandra",resources=cronjobs,verbs=get;list;watch;create;update;delete

func (r *K8ssandraClusterReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx).WithValues("K8ssandraCluster", req.NamespacedName)

	kc := &api.K8ssandraCluster{}
	err := r.Get(ctx, req.NamespacedName, kc)
	if err != nil {
		if errors.IsNotFound(err) {
			return ctrl.Result{}, nil
		}
		return ctrl.Result{}, err
	}

	kc = kc.DeepCopy()
	patch := client.MergeFrom(kc.DeepCopy())
	result, err := r.reconcile(ctx, kc, logger)
	if kc.GetDeletionTimestamp() == nil {
		if err != nil {
			kc.Status.Error = err.Error()
			r.Recorder.Eventf(kc, nil, corev1.EventTypeWarning, "ReconcileError", "ReconcileError", err.Error())
		} else {
			kc.Status.Error = "None"
		}
		if patchErr := r.Status().Patch(ctx, kc, patch); patchErr != nil {
			logger.Error(patchErr, "failed to update k8ssandracluster status")
		} else {
			logger.Info("updated k8ssandracluster status")
		}
	}
	return result, err
}

func (r *K8ssandraClusterReconciler) reconcile(ctx context.Context, kc *api.K8ssandraCluster, kcLogger logr.Logger) (ctrl.Result, error) {
	if recResult := r.checkDeletion(ctx, kc, kcLogger); recResult.Completed() {
		return recResult.Output()
	}

	if recResult := r.checkFinalizer(ctx, kc, kcLogger); recResult.Completed() {
		return recResult.Output()
	}

	if err := validateK8ssandraCluster(*kc); err != nil {
		return reconcile.Result{}, err
	}

	if kc.Spec.Cassandra == nil {
		// TODO handle the scenario of CassandraClusterTemplate being set to nil after having a non-nil value
		return ctrl.Result{}, nil
	}

	// Reconcile the ReplicatedSecret and superuserSecret first (otherwise CassandraDatacenter will not start)

	if recResult := r.reconcileSuperuserSecret(ctx, kc, kcLogger); recResult.Completed() {
		return recResult.Output()
	}

	if recResult := r.reconcileReaperSecrets(ctx, kc, kcLogger); recResult.Completed() {
		return recResult.Output()
	}

	if medusaSecretResult := r.reconcileMedusaSecrets(ctx, kc, kcLogger); medusaSecretResult.Completed() {
		return medusaSecretResult.Output()
	}

	kcLogger.Info("Reconciling replicated secrets")

	if recResult := r.reconcileReplicatedSecret(ctx, kc, kcLogger); recResult.Completed() {
		return recResult.Output()
	}

	if medusaRecResult := r.reconcileMedusaReplicatedSecret(ctx, kc, kcLogger); medusaRecResult.Completed() {
		return medusaRecResult.Output()
	}

	var actualDcs []*cassdcapi.CassandraDatacenter
	if recResult, dcs := r.reconcileDatacenters(ctx, kc, kcLogger); recResult.Completed() {
		return recResult.Output()
	} else {
		actualDcs = dcs
	}

	kcLogger.Info("All DCs reconciled")

	if recResult := r.afterCassandraReconciled(ctx, kc, actualDcs, kcLogger); recResult.Completed() {
		return recResult.Output()
	}

	if res := updateStatus(ctx, r.Client, kc); res.Completed() {
		return res.Output()
	}

	kcLogger.Info("Finished reconciling the k8ssandracluster")

	return result.Done().Output()
}

func (r *K8ssandraClusterReconciler) afterCassandraReconciled(ctx context.Context, kc *api.K8ssandraCluster, dcs []*cassdcapi.CassandraDatacenter, logger logr.Logger) result.ReconcileResult {
	for i, dcTemplate := range kc.Spec.Cassandra.Datacenters {
		dc := dcs[i]
		dcKey := utils.GetKey(dc)
		logger := logger.WithValues("CassandraDatacenter", dcKey)
		logger.Info("Reconciling Reaper for dc " + dc.DatacenterName())
		if remoteClient, err := r.ClientCache.GetRemoteClient(dcTemplate.K8sContext); err != nil {
			logger.Error(err, "Failed to get remote client")
			return result.Error(err)
		} else if recResult := r.reconcileCassandraDCTelemetry(ctx, kc, dcTemplate, dc, logger, remoteClient); recResult.Completed() {
			return recResult
		} else if recResult := r.reconcileReaper(ctx, kc, dcTemplate, dc, logger, remoteClient); recResult.Completed() {
			return recResult
		}
	}
	return result.Continue()
}

func updateStatus(ctx context.Context, r client.Client, kc *api.K8ssandraCluster) result.ReconcileResult {
	if AllowUpdate(kc) {
		if metav1.HasAnnotation(kc.ObjectMeta, api.AutomatedUpdateAnnotation) {
			if kc.Annotations[api.AutomatedUpdateAnnotation] == string(api.AllowUpdateOnce) {
				delete(kc.Annotations, api.AutomatedUpdateAnnotation)
				if err := r.Update(ctx, kc); err != nil {
					return result.Error(err)
				}
			}
		}
		kc.Status.SetConditionStatus(api.ClusterRequiresUpdate, corev1.ConditionFalse)
	}

	kc.Status.ObservedGeneration = kc.Generation
	if err := r.Status().Update(ctx, kc); err != nil {
		return result.Error(err)
	}

	return result.Continue()
}

// SetupWithManager sets up the controller with the Manager.
func (r *K8ssandraClusterReconciler) SetupWithManager(ctx context.Context, mgr ctrl.Manager, clusters []cluster.Cluster) error {
	if err := indexK8ssandraClusterByMedusaConfigRef(ctx, mgr); err != nil {
		return err
	}
	if err := indexK8ssandraClusterByEncryptionSecretRef(ctx, mgr); err != nil {
		return err
	}

	cb := ctrl.NewControllerManagedBy(mgr).
		For(&api.K8ssandraCluster{}, builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.AnnotationChangedPredicate{})))

	clusterLabelFilter := func(_ context.Context, mapObj client.Object) []reconcile.Request {
		requests := make([]reconcile.Request, 0)

		kcName := labels.GetLabel(mapObj, api.K8ssandraClusterNameLabel)
		kcNamespace := labels.GetLabel(mapObj, api.K8ssandraClusterNamespaceLabel)

		if kcName != "" && kcNamespace != "" {
			requests = append(requests, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: kcNamespace, Name: kcName}})
		}
		return requests
	}

	// Use a more specific filter for Endpoints because we are only interested in one particular service.
	endpointsFilter := func(ctx context.Context, mapObj client.Object) []reconcile.Request {
		requests := make([]reconcile.Request, 0)

		kcName := labels.GetLabel(mapObj, api.K8ssandraClusterNameLabel)
		kcNamespace := labels.GetLabel(mapObj, api.K8ssandraClusterNamespaceLabel)

		if kcName != "" && kcNamespace != "" && strings.HasSuffix(mapObj.GetName(), "all-pods-service") {
			requests = append(requests, reconcile.Request{NamespacedName: types.NamespacedName{Namespace: kcNamespace, Name: kcName}})
		}
		return requests
	}

	// When a MedusaConfiguration changes, find all K8ssandraCluster objects that reference it by name via the field index and enqueue them for reconciliation.
	medusaConfigFilter := func(ctx context.Context, obj client.Object) []reconcile.Request {
		kcList := &api.K8ssandraClusterList{}
		if err := r.List(ctx, kcList,
			client.InNamespace(obj.GetNamespace()),
			client.MatchingFields{MedusaConfigurationRefIndex: obj.GetName()},
		); err != nil {
			return nil
		}
		requests := make([]reconcile.Request, len(kcList.Items))
		for i, kc := range kcList.Items {
			requests[i] = reconcile.Request{NamespacedName: types.NamespacedName{
				Namespace: kc.Namespace,
				Name:      kc.Name,
			}}
		}
		return requests
	}

	encryptionSecretFilter := func(ctx context.Context, obj client.Object) []reconcile.Request {
		kcList := &api.K8ssandraClusterList{}
		if err := r.List(ctx, kcList, client.MatchingFields{
			EncryptionSecretRefIndex: types.NamespacedName{
				Namespace: obj.GetNamespace(),
				Name:      obj.GetName(),
			}.String(),
		}); err != nil {
			return nil
		}
		requests := make([]reconcile.Request, len(kcList.Items))
		for i, kc := range kcList.Items {
			requests[i] = reconcile.Request{NamespacedName: types.NamespacedName{
				Namespace: kc.Namespace,
				Name:      kc.Name,
			}}
		}
		return requests
	}

	cb = cb.Watches(&cassdcapi.CassandraDatacenter{},
		handler.EnqueueRequestsFromMapFunc(clusterLabelFilter))
	cb = cb.Watches(&reaperapi.Reaper{},
		handler.EnqueueRequestsFromMapFunc(clusterLabelFilter))
	cb = cb.Watches(&corev1.ConfigMap{},
		handler.EnqueueRequestsFromMapFunc(clusterLabelFilter))
	cb = cb.Watches(&discoveryv1.EndpointSlice{},
		handler.EnqueueRequestsFromMapFunc(endpointsFilter))
	cb = cb.Watches(&medusaapi.MedusaConfiguration{},
		handler.EnqueueRequestsFromMapFunc(medusaConfigFilter), builder.WithPredicates(predicate.GenerationChangedPredicate{}))
	cb = cb.Watches(&corev1.Secret{},
		handler.EnqueueRequestsFromMapFunc(encryptionSecretFilter))

	for _, c := range clusters {
		cb = cb.WatchesRawSource(source.Kind(c.GetCache(), &cassdcapi.CassandraDatacenter{},
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, obj *cassdcapi.CassandraDatacenter) []reconcile.Request {
				return clusterLabelFilter(ctx, obj)
			})))
		cb = cb.WatchesRawSource(source.Kind(c.GetCache(), &reaperapi.Reaper{},
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, obj *reaperapi.Reaper) []reconcile.Request {
				return clusterLabelFilter(ctx, obj)
			})))
		cb = cb.WatchesRawSource(source.Kind(c.GetCache(), &corev1.ConfigMap{},
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, obj *corev1.ConfigMap) []reconcile.Request {
				return clusterLabelFilter(ctx, obj)
			})))
		cb = cb.WatchesRawSource(source.Kind(c.GetCache(), &corev1.Secret{},
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, obj *corev1.Secret) []reconcile.Request {
				return encryptionSecretFilter(ctx, obj)
			})))
		cb = cb.WatchesRawSource(source.Kind(c.GetCache(), &discoveryv1.EndpointSlice{},
			handler.TypedEnqueueRequestsFromMapFunc(func(ctx context.Context, obj *discoveryv1.EndpointSlice) []reconcile.Request {
				return clusterLabelFilter(ctx, obj)
			})))
	}

	return cb.Complete(r)
}
