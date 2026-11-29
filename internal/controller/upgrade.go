package controller

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	cctlv1alpha1 "github.com/M0BBU/cctl/api/v1alpha1"
)

// UpgradeReconciler moves the cluster's nodes to its ClusterVersion, one at a
// time and the control plane first. It tells a node to move by annotating it,
// which the node's agent acts on.
type UpgradeReconciler struct {
	// Client reads from the cache.
	Client client.Client
}

func (r *UpgradeReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var version cctlv1alpha1.ClusterVersion
	if err := r.Client.Get(ctx, req.NamespacedName, &version); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	return ctrl.Result{}, nil
}

func (r *UpgradeReconciler) SetupWithManager(mgr ctrl.Manager) error {
	// A change to any node is a reason to look at the upgrade again.
	nodes := handler.EnqueueRequestsFromMapFunc(func(context.Context, client.Object) []reconcile.Request {
		return []reconcile.Request{{
			NamespacedName: types.NamespacedName{Name: cctlv1alpha1.ClusterVersionName},
		}}
	})
	return ctrl.NewControllerManagedBy(mgr).
		For(&cctlv1alpha1.ClusterVersion{}).
		Watches(&corev1.Node{}, nodes).
		Complete(r)
}
