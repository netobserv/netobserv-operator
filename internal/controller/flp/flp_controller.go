package flp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	flowslatest "github.com/netobserv/netobserv-operator/api/flowcollector/v1beta2"
	sliceslatest "github.com/netobserv/netobserv-operator/api/flowcollectorslice/v1alpha1"
	metricslatest "github.com/netobserv/netobserv-operator/api/flowmetrics/v1alpha1"
	"github.com/netobserv/netobserv-operator/internal/controller/constants"
	"github.com/netobserv/netobserv-operator/internal/controller/flp/fmstatus"
	"github.com/netobserv/netobserv-operator/internal/controller/flp/slicesstatus"
	"github.com/netobserv/netobserv-operator/internal/controller/reconcilers"
	"github.com/netobserv/netobserv-operator/internal/pkg/helper"
	"github.com/netobserv/netobserv-operator/internal/pkg/manager"
	"github.com/netobserv/netobserv-operator/internal/pkg/manager/enqueuer"
	"github.com/netobserv/netobserv-operator/internal/pkg/manager/status"
	"github.com/netobserv/netobserv-operator/internal/pkg/watchers"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

const (
	ctrlName = "flp"
)

// Reconciler reconciles the current flowlogs-pipeline state with the desired configuration
type Reconciler struct {
	client.Client
	mgr              *manager.Manager
	ctrlQ            enqueuer.Static
	managedQ         enqueuer.Dynamic
	watcher          *watchers.Watcher
	status           status.Instance
	currentNamespace string
}

func Start(ctx context.Context, mgr *manager.Manager) (manager.PostCreateHook, error) {
	log := log.FromContext(ctx)
	log.Info("Starting Flowlogs Pipeline parent controller")

	r := Reconciler{
		Client: mgr.Client,
		mgr:    mgr,
		status: mgr.Status.ForComponent(status.FLPParent),
	}
	builder := ctrl.NewControllerManagedBy(mgr).
		For(&flowslatest.FlowCollector{}, reconcilers.IgnoreStatusChange).
		Named(ctrlName).
		Watches(
			&metricslatest.FlowMetric{},
			handler.EnqueueRequestsFromMapFunc(func(_ context.Context, o client.Object) []reconcile.Request {
				if o.GetNamespace() == r.currentNamespace {
					return []reconcile.Request{{NamespacedName: constants.FlowCollectorName}}
				}
				return nil
			}),
			reconcilers.IgnoreStatusChange,
		).
		Watches(
			&sliceslatest.FlowCollectorSlice{},
			handler.EnqueueRequestsFromMapFunc(func(_ context.Context, _ client.Object) []reconcile.Request {
				// Since all slices are merged into a single FLP config, we're using a single-keyed reconcile request
				// rather than EnqueueRequestForObject, so events for all modified slices don't pile up.
				return []reconcile.Request{{NamespacedName: constants.FlowCollectorName}}
			}),
			reconcilers.IgnoreStatusChange,
		)

	ctrl, err := builder.Build(&r)
	if err != nil {
		return nil, err
	}
	r.ctrlQ = mgr.NewStaticControllerEnqueuer(ctrlName, ctrl)
	r.managedQ = mgr.NewDynamicControllerEnqueuer(ctrlName+"-managed", ctrl)
	r.watcher = watchers.NewWatcher(
		mgr.NewDynamicControllerEnqueuer(ctrlName+"-watcher", ctrl),
		mgr.Config.Namespace,
	)

	return nil, nil
}

type subReconciler interface {
	context(context.Context) context.Context
	reconcile(context.Context, *flowslatest.FlowCollector, *metricslatest.FlowMetricList, []*sliceslatest.FlowCollectorSlice, []flowslatest.SubnetLabel) error
	getStatus() *status.Instance
}

// Reconcile is the controller entry point for reconciling current state with desired state.
// It manages the controller status at a high level. Business logic is delegated into `reconcile`.
func (r *Reconciler) Reconcile(ctx context.Context, _ ctrl.Request) (ctrl.Result, error) {
	l := log.Log.WithName("flp") // clear context (too noisy)
	ctx = log.IntoContext(ctx, l)

	// Get flowcollector & create dedicated client
	clh, fc, err := helper.NewFlowCollectorClientHelper(ctx, r.Client)
	if err != nil {
		return ctrl.Result{}, fmt.Errorf("failed to get FlowCollector: %w", err)
	}
	r.managedQ.ResetActiveWatches()
	if fc == nil {
		// Delete case
		return ctrl.Result{}, nil
	}

	// FlowCollector is being deleted: stop early, don't try to create or update anything
	if reconcilers.IsMarkedForDeletion(fc) {
		return ctrl.Result{}, nil
	}

	commit := r.status.Reset()
	defer commit(ctx, r.Client)

	err = r.reconcile(ctx, clh, fc)
	if err != nil {
		l.Error(err, "FLP reconcile failure")
		if !r.status.HasFailure() {
			reason := "FLPError"
			var ke *reconcilers.KafkaError
			if errors.As(err, &ke) {
				reason = "FLPKafkaError"
			}
			r.status.SetFailure(reason, err.Error())
		}
		return ctrl.Result{}, err
	}

	if fc.Spec.OnHold() {
		r.status.SetUnused("FlowCollector is on hold")
	} else {
		r.status.SetReady()
	}
	if r.mgr.Status.NeedsRequeue() {
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}
	return ctrl.Result{}, nil
}

func (r *Reconciler) reconcile(ctx context.Context, clh *helper.Client, fc *flowslatest.FlowCollector) error {
	log := log.FromContext(ctx)

	ns := helper.GetOperandsNamespace(&fc.Spec, r.mgr.Config)
	r.currentNamespace = ns
	previousNamespace := r.status.GetDeployedNamespace(fc)
	loki := helper.NewLokiConfig(&fc.Spec.Loki, ns)
	cmn := r.newCommonInfo(clh, ns, &loki)

	r.watcher.Reset(ns)

	// Auto-detect subnets
	var subnetLabels []flowslatest.SubnetLabel
	if r.mgr.ClusterInfo.IsOpenShift() && fc.Spec.Processor.HasAutoDetectNetworks() {
		var err error
		subnetLabels, err = r.getOpenShiftSubnets(ctx)
		if err != nil {
			log.Error(err, "error while reading subnet definitions")
			r.status.SetDegraded("SubnetDetectionError", fmt.Sprintf("subnet auto-detect failed: %v", err))
		}
	}

	// List custom metrics
	fm := metricslatest.FlowMetricList{}
	if err := r.Client.List(ctx, &fm, &client.ListOptions{Namespace: ns}); err != nil {
		return r.status.Error("CantListFlowMetrics", err)
	}
	fmstatus.Reset()
	defer fmstatus.Sync(ctx, r.Client, &fm)

	// List flowcollector slices
	fcSlices := []*sliceslatest.FlowCollectorSlice{}
	if fc.Spec.IsSliceEnabled() {
		list := sliceslatest.FlowCollectorSliceList{}
		if err := r.Client.List(ctx, &list); err != nil {
			return r.status.Error("CantListFlowCollectorSlices", err)
		}
		// Sort alphabetically
		slices.SortFunc(list.Items, func(a, b sliceslatest.FlowCollectorSlice) int {
			return strings.Compare(a.Name, b.Name)
		})
		slicesstatus.Reset(&list)
		defer slicesstatus.Sync(ctx, r.Client, &list)

		fcSlices = limitSlices(&fc.Spec, list.Items)
	}

	// Create sub-reconcilers
	// TODO: refactor to move these subReconciler allocations in `Start`. It will involve some decoupling work, as currently
	// `reconcilers.Common` is dependent on the FlowCollector object, which isn't known at start time.
	images := map[reconcilers.ImageRef]string{reconcilers.MainImage: r.mgr.Config.FlowlogsPipelineImage}
	reconcilers := []subReconciler{
		newInformerReconciler(cmn.NewInstance(images, r.mgr.Status.ForComponent(status.FLPInformers))),
		newMonolithReconciler(cmn.NewInstance(images, r.mgr.Status.ForComponent(status.FLPMonolith))),
		newTransformerReconciler(cmn.NewInstance(images, r.mgr.Status.ForComponent(status.FLPTransformer))),
	}

	// Check namespace changed
	if ns != previousNamespace {
		// Update namespace in status
		if err := r.status.SetDeployedNamespace(ctx, r.Client, ns); err != nil {
			return r.status.Error("ChangeNamespaceError", err)
		}
	}

	for _, sr := range reconcilers {
		if err := sr.reconcile(sr.context(ctx), fc, &fm, fcSlices, subnetLabels); err != nil {
			return sr.getStatus().Error("FLPReconcileError", err)
		}
	}

	// Track exporter status
	r.updateExporterStatuses(fc)

	return nil
}

func (r *Reconciler) updateExporterStatuses(fc *flowslatest.FlowCollector) {
	r.mgr.Status.ClearExporters()
	for i, exp := range fc.Spec.Exporters {
		if exp == nil {
			continue
		}
		name := fmt.Sprintf("%s-export-%d", strings.ToLower(string(exp.Type)), i)
		r.mgr.Status.SetExporterStatus(name, string(exp.Type), string(status.StatusReady), "Configured", "")
	}
}

func (r *Reconciler) newCommonInfo(clh *helper.Client, ns string, loki *helper.LokiConfig) reconcilers.Common {
	return reconcilers.Common{
		Enqueuer:        r.ctrlQ,
		ManagedEnqueuer: r.managedQ,
		Client:          *clh,
		Namespace:       ns,
		ClusterInfo:     r.mgr.ClusterInfo,
		Watcher:         r.watcher,
		Loki:            loki,
		Vendor:          r.mgr.Config.Vendor,
		TLSConfig:       r.mgr.ClusterInfo.GetComponentTLSConfig(),
	}
}

func annotateKafkaExporterCerts(ctx context.Context, info *reconcilers.Common, exp []*flowslatest.FlowCollectorExporter, annotations map[string]string) error {
	for i, exporter := range exp {
		if exporter.Type == flowslatest.KafkaExporter {
			if err := annotateKafkaCerts(ctx, info, &exporter.Kafka, fmt.Sprintf("kafka-export-%d", i), annotations); err != nil {
				return err
			}
		}
	}
	return nil
}

func annotateKafkaCerts(ctx context.Context, info *reconcilers.Common, spec *flowslatest.FlowCollectorKafka, prefix string, annotations map[string]string) error {
	caDigest, userDigest, err := info.Watcher.ProcessMTLSCerts(ctx, info.Client, &spec.TLS, info.Namespace)
	if err != nil {
		return reconcilers.WrapKafkaError(err)
	}
	if caDigest != "" {
		annotations[watchers.Annotation(prefix+"-ca")] = caDigest
	}
	if userDigest != "" {
		annotations[watchers.Annotation(prefix+"-user")] = userDigest
	}
	if spec.SASL.UseSASL() {
		saslDigest1, saslDigest2, err := info.Watcher.ProcessSASL(ctx, info.Client, &spec.SASL, info.Namespace)
		if err != nil {
			return reconcilers.WrapKafkaError(err)
		}
		if saslDigest1 != "" {
			annotations[watchers.Annotation(prefix+"-sd1")] = saslDigest1
		}
		if saslDigest2 != "" {
			annotations[watchers.Annotation(prefix+"-sd2")] = saslDigest2
		}
	}
	return nil
}

func reconcileMonitoringCerts(ctx context.Context, info *reconcilers.Common, tlsConfig *flowslatest.ServerTLS, ns string) error {
	if tlsConfig.Type == flowslatest.TLSProvided && tlsConfig.Provided != nil {
		_, err := info.Watcher.ProcessCertRef(ctx, info.Client, tlsConfig.Provided, ns)
		if err != nil {
			return err
		}
	}
	if !tlsConfig.InsecureSkipVerify && tlsConfig.ProvidedCAFile != nil && tlsConfig.ProvidedCAFile.File != "" {
		_, err := info.Watcher.ProcessFileReference(ctx, info.Client, *tlsConfig.ProvidedCAFile, ns)
		if err != nil {
			return err
		}
	}

	return nil
}
