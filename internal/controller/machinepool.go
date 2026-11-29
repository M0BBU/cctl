package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	cctlv1alpha1 "github.com/M0BBU/cctl/api/v1alpha1"
)

const _poolLabel = "cctl.cleinad.com/pool"

// MachinePoolReconciler reconciles a pool of machines.
// It reads the MachinePool spec and creates the correct number of Machine CRDs
// for the MachineReconciler to actually spawn and reconcile.
type MachinePoolReconciler struct {
	// Client reads from the cache.
	Client client.Client
	// APIReader reads from the API server, not the cache, so that a reconcile
	// sees the machines the last one created or deleted.
	APIReader client.Reader
}

func (r *MachinePoolReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var pool cctlv1alpha1.MachinePool
	if err := r.Client.Get(ctx, req.NamespacedName, &pool); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !pool.DeletionTimestamp.IsZero() {
		return ctrl.Result{}, nil
	}

	machines, err := r.getActiveMachines(ctx, &pool)
	if err != nil {
		return ctrl.Result{}, err
	}

	want, have := pool.Spec.Replicas, int32(len(machines))
	toCreate, toDelete := want-have, have-want
	errs := errors.Join(
		r.createMachines(ctx, &pool, toCreate),
		r.deleteMachines(ctx, machines, toDelete),
		r.updateStatus(ctx, &pool, machines),
	)
	return ctrl.Result{}, errs
}

func (r *MachinePoolReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&cctlv1alpha1.MachinePool{}).
		Owns(&cctlv1alpha1.Machine{}).
		Complete(r)
}

func (r *MachinePoolReconciler) getActiveMachines(
	ctx context.Context,
	pool *cctlv1alpha1.MachinePool,
) ([]*cctlv1alpha1.Machine, error) {

	// Use APIReader here so that we hit the APIServer directly and get read our
	// own writes consistency. :)
	var list cctlv1alpha1.MachineList
	if err := r.APIReader.List(ctx, &list, client.MatchingLabels{_poolLabel: pool.Name}); err != nil {
		return nil, err
	}

	var machines []*cctlv1alpha1.Machine
	for _, m := range list.Items {
		if m.DeletionTimestamp.IsZero() && metav1.IsControlledBy(&m, pool) {
			machines = append(machines, &m)
		}
	}
	return machines, nil
}

func (r *MachinePoolReconciler) createMachines(
	ctx context.Context,
	pool *cctlv1alpha1.MachinePool,
	num int32,
) error {
	// If num is negative, the for range loop is a noop so we technically don't
	// need this, but this makes it more explicit.
	if num < 0 {
		return nil
	}

	var errs error
	for range num {
		m, err := r.newMachine(pool)
		if err != nil {
			errs = errors.Join(errs, err)
			continue
		}
		if err := r.Client.Create(ctx, m); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	return errs
}

func (r *MachinePoolReconciler) deleteMachines(
	ctx context.Context,
	machines []*cctlv1alpha1.Machine,
	num int32,
) error {
	// Same reason as createMachines.
	if num < 0 {
		return nil
	}

	// Sort machines by NotReady first, then newest.
	slices.SortFunc(machines, func(a, b *cctlv1alpha1.Machine) int {
		if ra, rb := isReady(a), isReady(b); ra != rb {
			if rb {
				return -1
			}
			return 1
		}
		return b.CreationTimestamp.Compare(a.CreationTimestamp.Time)
	})

	var errs error
	for i := range num {
		m := machines[i]
		if err := r.Client.Delete(ctx, m); err != nil {
			errs = errors.Join(errs, err)
		}
	}
	return errs
}

func (r *MachinePoolReconciler) updateStatus(
	ctx context.Context,
	pool *cctlv1alpha1.MachinePool,
	machines []*cctlv1alpha1.Machine,
) error {

	want, have := int(pool.Spec.Replicas), int(len(machines))
	ready := 0
	for _, m := range machines {
		if isReady(m) {
			ready++
		}
	}

	orig := pool.DeepCopy()
	pool.Status.ObservedGeneration = pool.Generation
	pool.Status.Replicas = int32(have)
	pool.Status.ReadyReplicas = int32(ready)

	status, reason, message := metav1.ConditionFalse, "", ""
	switch {
	case have < want:
		reason = cctlv1alpha1.ReasonScalingUp
		message = fmt.Sprintf("%d of %d machines exist", have, want)
	case want < have:
		reason = cctlv1alpha1.ReasonScalingDown
		message = fmt.Sprintf("%d machines, want %d", have, want)
	case ready < want:
		reason = cctlv1alpha1.ReasonMachineNotReady
		message = fmt.Sprintf("%d of %d machines ready", ready, want)
	default:
		status = metav1.ConditionTrue
		reason = cctlv1alpha1.ReasonAllMachinesReady
	}
	meta.SetStatusCondition(&pool.Status.Conditions, metav1.Condition{
		Type:               cctlv1alpha1.MachinePoolReady,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: pool.Generation,
	})
	if equality.Semantic.DeepEqual(orig.Status, pool.Status) {
		return nil
	}
	return r.Client.Status().Patch(ctx, pool, client.MergeFrom(orig))
}

func (r *MachinePoolReconciler) newMachine(
	pool *cctlv1alpha1.MachinePool,
) (*cctlv1alpha1.Machine, error) {

	machine := &cctlv1alpha1.Machine{
		ObjectMeta: metav1.ObjectMeta{
			GenerateName: pool.Name + "-",
			Labels:       map[string]string{_poolLabel: pool.Name},
		},
		Spec: pool.Spec.Template.Spec,
	}
	return machine, controllerutil.SetControllerReference(pool, machine, r.Client.Scheme())
}

func isReady(m *cctlv1alpha1.Machine) bool {
	return meta.IsStatusConditionTrue(m.Status.Conditions, cctlv1alpha1.MachineReady)
}
