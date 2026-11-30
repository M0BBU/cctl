package controller

import (
	"errors"
	"context"
	"time"

	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"

	cctlv1alpha1 "github.com/M0BBU/cctl/api/v1alpha1"
	"github.com/M0BBU/cctl/internal/provider"
)

const _machineFinalizer = "cctl.cleinad.com/machine"

// MachineReconciler takes one machine from nothing to a node in the cluster,
// and back again when it's deleted.
type MachineReconciler struct {
	Client client.Client
	// APIReader reads from the API server, for the types no controller
	// watches.
	APIReader client.Reader
	// Provider is where the machines' hosts come from.
	Provider provider.Provider
	// NetworkCIDR is the cluster network, which a new host finds its address
	// in.
	NetworkCIDR string
}

func (r *MachineReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var machine cctlv1alpha1.Machine
	if err := r.Client.Get(ctx, req.NamespacedName, &machine); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !machine.DeletionTimestamp.IsZero() {
		if !controllerutil.ContainsFinalizer(&machine, _machineFinalizer) {
			log.FromContext(ctx).Info("skipping machine delete, no finalizer", "name", machine.Name)
            return ctrl.Result{}, nil
        }

		ok, err := r.deleteHost(ctx, &machine)
		if err != nil {
			return ctrl.Result{}, err
		}
		if ok {
			controllerutil.RemoveFinalizer(&machine, _machineFinalizer)
			return ctrl.Result{}, r.Client.Update(ctx, &machine)
		}
		log.FromContext(ctx).Info("machine pending delete", "name", machine.Name)
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}

	if controllerutil.AddFinalizer(&machine, _machineFinalizer) {
		return ctrl.Result{}, r.Client.Update(ctx, &machine)
	}

	host, err := r.Provider.Get(ctx, machine.Name)
	if errors.Is(err, provider.ErrNotFound) {
		host, err = r.createHost(ctx, &machine)
	}
	if err != nil {
		return ctrl.Result{}, err
	}
	// TODO: wait for the host's address and its node, and report status.
	log.FromContext(ctx).Info("reconciling machine", "host", host.ID)
	return ctrl.Result{}, nil
}

func (r *MachineReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&cctlv1alpha1.Machine{}).
		Complete(r)
}

func (r *MachineReconciler) deleteHost(
	ctx context.Context,
	machine *cctlv1alpha1.Machine,
) (bool, error) {

	err := r.Provider.Delete(ctx, machine.Name)
	if err != nil {
		return false, err
	}

	_, err = r.Provider.Get(ctx, machine.Name)
	if err == nil {
		return false, nil
	}
	if !errors.Is(err, provider.ErrNotFound) {
		return false, err
	}
	return true, nil
}

// createHost creates the machine's host, set up to join the cluster by
// itself.
func (r *MachineReconciler) createHost(
	ctx context.Context,
	machine *cctlv1alpha1.Machine,
) (provider.Host, error) {

	userData, err := r.userData(ctx, machine)
	if err != nil {
		return provider.Host{}, err
	}
	return r.Provider.Create(ctx, provider.HostSpec{
		Name:       machine.Name,
		UserData:   string(userData),
		ServerType: machine.Spec.ServerType,
		Image:      machine.Spec.Image,
		Location:   machine.Spec.Location,
	})
}
