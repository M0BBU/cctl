package controller

import (
	"context"
	"errors"
	"net/netip"
	"time"

	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	cctlv1alpha1 "github.com/M0BBU/cctl/api/v1alpha1"
	"github.com/M0BBU/cctl/internal/provider"
)

const (
	_machineFinalizer = "cctl.cleinad.com/machine"
	_bootstrapTimeout = 15 * time.Minute

	_drainTimeout = 5 * time.Minute
)

// MachineReconciler reconciles the machines in the cluster to nodes having
// joined the cluster.
type MachineReconciler struct {
	Client client.Client
	// APIReader reads from the API server, for the types no controller
	// watches.
	APIReader client.Reader
	// Provider is where the machines' hosts come from.
	Provider provider.Provider
	// NetworkCIDR is the cluster network, which a new host finds its address
	// in.
	NetworkCIDR netip.Prefix
	// Events records what happens to a machine, for kubectl describe.
	Events events.EventRecorder
}

func (r *MachineReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var machine cctlv1alpha1.Machine
	if err := r.Client.Get(ctx, req.NamespacedName, &machine); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	orig := machine.DeepCopy()
	var (
		result ctrl.Result
		err    error
	)
	if !machine.DeletionTimestamp.IsZero() {
		result, err = r.ensureDeleted(ctx, &machine)
	} else {
		if controllerutil.AddFinalizer(&machine, _machineFinalizer) {
			return ctrl.Result{}, r.Client.Update(ctx, &machine)
		}
		result, err = r.ensureCreated(ctx, &machine)
	}
	r.recordTransition(orig, &machine)
	return result, errors.Join(err, r.patchStatus(ctx, orig, &machine))
}

func (r *MachineReconciler) SetupWithManager(mgr ctrl.Manager) error {
	// A machine's node has its name.
	nodes := handler.EnqueueRequestsFromMapFunc(func(_ context.Context, node client.Object) []reconcile.Request {
		return []reconcile.Request{{
			NamespacedName: types.NamespacedName{Name: node.GetName()},
		}}
	})
	return ctrl.NewControllerManagedBy(mgr).
		For(&cctlv1alpha1.Machine{}).
		Watches(&corev1.Node{}, nodes).
		Complete(r)
}

func (r *MachineReconciler) ensureDeleted(
	ctx context.Context,
	machine *cctlv1alpha1.Machine,
) (ctrl.Result, error) {

	if !controllerutil.ContainsFinalizer(machine, _machineFinalizer) {
		log.FromContext(ctx).Info("skipping machine delete, no finalizer", "name", machine.Name)
		return ctrl.Result{}, nil
	}

	setReady(machine, cctlv1alpha1.ReasonDeleting, "")

	node, err := r.getNode(ctx, machine)
	if err != nil {
		return ctrl.Result{}, err
	}
	if node != nil && time.Since(machine.DeletionTimestamp.Time) < _drainTimeout {
		drained, err := r.drainNode(ctx, node)
		if err != nil {
			setReady(machine, cctlv1alpha1.ReasonDeleting, err.Error())
			return ctrl.Result{}, err
		}
		if !drained {
			setReady(machine, cctlv1alpha1.ReasonDeleting, "draining node")
			return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
		}
	}

	ok, err := r.Provider.Delete(ctx, machine.Name)
	if err != nil {
		setReady(machine, cctlv1alpha1.ReasonDeleting, err.Error())
		return ctrl.Result{}, err
	}
	if !ok {
		log.FromContext(ctx).Info("machine pending delete", "name", machine.Name)
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}

	if node != nil {
		if err := client.IgnoreNotFound(r.Client.Delete(ctx, node)); err != nil {
			return ctrl.Result{}, err
		}
	}

	controllerutil.RemoveFinalizer(machine, _machineFinalizer)
	return ctrl.Result{}, r.Client.Update(ctx, machine)
}

func (r *MachineReconciler) ensureCreated(
	ctx context.Context,
	machine *cctlv1alpha1.Machine,
) (ctrl.Result, error) {
	var (
		host provider.Host
		err  error
	)

	if machine.Status.ProviderID == "" {
		host, err = r.ensureHost(ctx, machine)
		if err != nil {
			setReady(machine, cctlv1alpha1.ReasonCreatingServer, err.Error())
			return ctrl.Result{}, err
		}
	} else {
		host, err = r.Provider.Get(ctx, machine.Name)
		if errors.Is(err, provider.ErrNotFound) {
			setReady(machine, cctlv1alpha1.ReasonServerLost, "server no longer exists in provider")
			return ctrl.Result{}, nil
		}
		if err != nil {
			return ctrl.Result{}, err
		}
	}

	node, err := r.getNode(ctx, machine)
	if err != nil {
		return ctrl.Result{}, err
	}
	if node != nil && machine.Status.NodeName == "" {
		log.FromContext(ctx).Info("node joined, deleting join token")
		if err := r.deleteJoinToken(ctx, machine); err != nil {
			return ctrl.Result{}, err
		}
	}

	log.FromContext(ctx).Info("reconciling machine", "host", host.ID)

	machine.Status.ProviderID = host.ID
	if host.Address != nil {
		machine.Status.Address = host.Address.String()
	}
	if node != nil {
		machine.Status.NodeName = node.Name
	}

	if machine.Status.NodeName == "" {
		remaining := time.Until(machine.CreationTimestamp.Add(_bootstrapTimeout))
		if remaining <= 0 {
			setReady(machine, cctlv1alpha1.ReasonBootstrapTimeout, "node did not join in time")
			return ctrl.Result{}, r.deleteJoinToken(ctx, machine)
		}
		if host.Address == nil {
			setReady(machine, cctlv1alpha1.ReasonCreatingServer, "waiting for the server's address")
			return ctrl.Result{RequeueAfter: min(5*time.Second, remaining)}, nil
		}
		setReady(machine, cctlv1alpha1.ReasonWaitingForNode, "")
		return ctrl.Result{RequeueAfter: remaining}, nil
	}

	switch {
	case node == nil:
		setReady(machine, cctlv1alpha1.ReasonWaitingForNode, "")
	case !nodeReady(node):
		setReady(machine, cctlv1alpha1.ReasonNodeNotReady, "")
	default:
		setReady(machine, cctlv1alpha1.ReasonNodeReady, "")
	}
	return ctrl.Result{}, nil
}

// ensureHost ensures that the host is created.
func (r *MachineReconciler) ensureHost(
	ctx context.Context,
	machine *cctlv1alpha1.Machine,
) (provider.Host, error) {

	bootstrap, err := r.bootstrapConfig(ctx, machine)
	if err != nil {
		return provider.Host{}, err
	}
	return r.Provider.Ensure(ctx, provider.HostSpec{
		Name:           machine.Name,
		AgentVersion:   bootstrap.AgentVersion,
		AuthorizedKeys: bootstrap.AuthorizedKeys,
		NodeConfig:     bootstrap.NodeConfig,
		ServerType:     machine.Spec.ServerType,
		Image:          machine.Spec.Image,
		Location:       machine.Spec.Location,
	})
}

// recordTransition records an event if the reason for the machine's Ready
// condition changed.
func (r *MachineReconciler) recordTransition(orig, machine *cctlv1alpha1.Machine) {
	was := meta.FindStatusCondition(orig.Status.Conditions, cctlv1alpha1.MachineReady)
	now := meta.FindStatusCondition(machine.Status.Conditions, cctlv1alpha1.MachineReady)
	if now == nil || (was != nil && was.Reason == now.Reason) {
		return
	}
	r.Events.Eventf(machine, nil, corev1.EventTypeNormal, now.Reason, "Reconcile", "%s", now.Message)
}

func setReady(
	machine *cctlv1alpha1.Machine,
	reason, message string,
) {
	status := metav1.ConditionFalse
	if reason == cctlv1alpha1.ReasonNodeReady {
		status = metav1.ConditionTrue
	}
	meta.SetStatusCondition(&machine.Status.Conditions, metav1.Condition{
		Type:               cctlv1alpha1.MachineReady,
		Status:             status,
		Reason:             reason,
		Message:            message,
		ObservedGeneration: machine.Generation,
	})
}

func (r *MachineReconciler) patchStatus(
	ctx context.Context,
	orig, machine *cctlv1alpha1.Machine,
) error {

	if equality.Semantic.DeepEqual(orig.Status, machine.Status) {
		return nil
	}
	return client.IgnoreNotFound(r.Client.Status().Patch(ctx, machine, client.MergeFrom(orig)))
}

// getNode returns the machine's node, or nil if it hasn't joined the cluster.
func (r *MachineReconciler) getNode(
	ctx context.Context,
	machine *cctlv1alpha1.Machine,
) (*corev1.Node, error) {

	var node corev1.Node
	err := r.Client.Get(ctx, client.ObjectKey{Name: machine.Name}, &node)
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &node, nil
}

func (r *MachineReconciler) drainNode(ctx context.Context, node *corev1.Node) (bool, error) {
	// 1. Cordon
	if !node.Spec.Unschedulable {
		orig := node.DeepCopy()
		node.Spec.Unschedulable = true
		if err := r.Client.Patch(ctx, node, client.MergeFrom(orig)); err != nil {
			return false, err
		}
	}

	// 2. List pods on this node directly from the apiserver
	var pods corev1.PodList
	if err := r.APIReader.List(ctx, &pods, client.MatchingFields{"spec.nodeName": node.Name}); err != nil {
		return false, err
	}

	// 3. Evict everything except static, DaemonSet, and finished pods
	remaining := 0
	for i := range pods.Items {
		pod := &pods.Items[i]
		if !shouldEvict(pod) {
			continue
		}
		remaining++
		if !pod.DeletionTimestamp.IsZero() {
			continue // already terminating
		}
		eviction := &policyv1.Eviction{
			ObjectMeta: metav1.ObjectMeta{Name: pod.Name, Namespace: pod.Namespace},
		}
		err := r.Client.SubResource("eviction").Create(ctx, pod, eviction)
		if apierrors.IsNotFound(err) || apierrors.IsTooManyRequests(err) {
			continue // gone, or temporarily blocked by a PDB; retry next tick
		}
		if err != nil {
			return false, err
		}
	}
	return remaining == 0, nil
}

func shouldEvict(pod *corev1.Pod) bool {
	if pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
		return false
	}
	if _, mirror := pod.Annotations[corev1.MirrorPodAnnotationKey]; mirror {
		return false
	}
	if owner := metav1.GetControllerOf(pod); owner != nil && owner.Kind == "DaemonSet" {
		return false
	}
	return true
}

func nodeReady(node *corev1.Node) bool {
	for _, c := range node.Status.Conditions {
		if c.Type == corev1.NodeReady {
			return c.Status == corev1.ConditionTrue
		}
	}
	return false
}
