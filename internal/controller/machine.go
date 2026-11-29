package controller

import (
	"context"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"

	cctlv1alpha1 "github.com/M0BBU/cctl/api/v1alpha1"
)

// MachineReconciler takes one machine from nothing to a node in the cluster,
// and back again when it's deleted.
type MachineReconciler struct {
	Client client.Client
}

func (r *MachineReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var machine cctlv1alpha1.Machine
	if err := r.Client.Get(ctx, req.NamespacedName, &machine); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	// TODO: create the server and wait for its node, or tear both down when
	// the machine is being deleted.
	log.FromContext(ctx).Info("reconciling machine", "role", machine.Spec.Role)
	return ctrl.Result{}, nil
}

func (r *MachineReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&cctlv1alpha1.Machine{}).
		Complete(r)
}
