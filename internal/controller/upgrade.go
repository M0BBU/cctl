package controller

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/version"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"

	cctlv1alpha1 "github.com/M0BBU/cctl/api/v1alpha1"
)

const (
	_controlPlaneLabel = "node-role.kubernetes.io/control-plane"
)

// UpgradeReconciler moves the cluster's nodes to its ClusterVersion, one at a
// time and the control plane first. It tells a node to move by annotating it,
// which the node's agent acts on.
type UpgradeReconciler struct {
	// Client reads from the cache.
	Client client.Client
	// APIReader reads directly from the API server (used by drainNode to list
	// pods without a pod informer).
	APIReader client.Reader
}

func (r *UpgradeReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	var cv cctlv1alpha1.ClusterVersion
	if err := r.Client.Get(ctx, req.NamespacedName, &cv); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	orig := cv.DeepCopy()

	var list corev1.NodeList
	if err := r.Client.List(ctx, &list); err != nil {
		return ctrl.Result{}, err
	}

	slices.SortFunc(list.Items, func(a, b corev1.Node) int {
		aCP, bCP := isControlPlane(&a), isControlPlane(&b)
		if aCP != bCP {
			if aCP {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Name, b.Name)
	})

	var (
		result  ctrl.Result
		err     error
		skewErr error
	)
	done, err := r.upgradeCctl(ctx, list.Items, cv.Spec.AgentVersion)
	if err == nil && done {
		if skewErr = validateK8sUpgrade(list.Items, cv.Spec.KubernetesVersion); skewErr == nil {
			result, err = r.upgradeK8s(ctx, list.Items, cv.Spec.KubernetesVersion)
		}
	}

	updateClusterVersionStatus(&cv, list.Items, skewErr)
	return result, errors.Join(err, r.patchStatus(ctx, orig, &cv))
}

func (r *UpgradeReconciler) SetupWithManager(mgr ctrl.Manager) error {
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

func (r *UpgradeReconciler) upgradeCctl(
	ctx context.Context,
	nodes []corev1.Node,
	target string,
) (bool, error) {
	for i := range nodes {
		node := &nodes[i]
		cur := node.Annotations[cctlv1alpha1.AgentVersionAnnotation]
		if cur != target {
			if node.Annotations[cctlv1alpha1.DesiredAgentVersionAnnotation] == target {
				return false, nil
			}
			err := r.patchNode(ctx, node, func(n *corev1.Node) {
				if n.Annotations == nil {
					n.Annotations = map[string]string{}
				}
				n.Annotations[cctlv1alpha1.DesiredAgentVersionAnnotation] = target
			})
			return false, err
		}
		// clear out the annotation once the upgrade is successful
		if _, ok := node.Annotations[cctlv1alpha1.DesiredAgentVersionAnnotation]; ok {
			if !nodeReady(node) {
				return false, nil
			}
			if err := r.patchNode(ctx, node, func(n *corev1.Node) {
				delete(n.Annotations, cctlv1alpha1.DesiredAgentVersionAnnotation)
			}); err != nil {
				return false, err
			}
		}
	}
	return true, nil
}

func (r *UpgradeReconciler) upgradeK8s(
	ctx context.Context,
	nodes []corev1.Node,
	target string,
) (ctrl.Result, error) {
	skipDrain := len(nodes) == 1
	for i := range nodes {
		node := &nodes[i]
		cur := node.Status.NodeInfo.KubeletVersion
		if cur != target {
			if node.Annotations[cctlv1alpha1.DesiredKubernetesVersionAnnotation] == target {
				return ctrl.Result{}, nil
			}
			if !skipDrain {
				drained, err := drainNode(ctx, r.Client, r.APIReader, node)
				if err != nil {
					return ctrl.Result{}, err
				}
				if !drained {
					return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
				}
			}
			// The first node we upgrade needs to be ran with kubeadm upgrade apply.
			// The upgrade mode annotation is what lets us signal that.
			upgradeApply := isControlPlane(node) && !anyControlPlaneAt(nodes, target)
			err := r.patchNode(ctx, node, func(n *corev1.Node) {
				if n.Annotations == nil {
					n.Annotations = map[string]string{}
				}
				n.Annotations[cctlv1alpha1.DesiredKubernetesVersionAnnotation] = target
				if upgradeApply {
					n.Annotations[cctlv1alpha1.UpgradeModeAnnotation] = "apply"
				}
			})
			return ctrl.Result{}, err
		}
		if _, ok := node.Annotations[cctlv1alpha1.DesiredKubernetesVersionAnnotation]; ok {
			if !nodeReady(node) {
				return ctrl.Result{}, nil
			}
			if err := r.patchNode(ctx, node, func(n *corev1.Node) {
				n.Spec.Unschedulable = false
				delete(n.Annotations, cctlv1alpha1.DesiredKubernetesVersionAnnotation)
				delete(n.Annotations, cctlv1alpha1.UpgradeModeAnnotation)
			}); err != nil {
				return ctrl.Result{}, err
			}
		}
	}
	return ctrl.Result{}, nil
}

func updateClusterVersionStatus(cv *cctlv1alpha1.ClusterVersion, nodes []corev1.Node, skewErr error) {
	var agentUpdated, k8sUpdated int32
	for i := range nodes {
		n := &nodes[i]
		if n.Annotations[cctlv1alpha1.AgentVersionAnnotation] == cv.Spec.AgentVersion {
			agentUpdated++
		}
		if n.Status.NodeInfo.KubeletVersion == cv.Spec.KubernetesVersion {
			k8sUpdated++
		}
	}

	total := int32(len(nodes))
	cv.Status.ObservedGeneration = cv.Generation
	cv.Status.Nodes = total
	cv.Status.Agent.UpdatedNodes = agentUpdated
	cv.Status.Kubernetes.UpdatedNodes = k8sUpdated

	agentCond := metav1.Condition{
		Type:               cctlv1alpha1.ClusterVersionAgentReady,
		Status:             metav1.ConditionTrue,
		Reason:             "UpToDate",
		ObservedGeneration: cv.Generation,
	}
	if agentUpdated < total {
		agentCond.Status = metav1.ConditionFalse
		agentCond.Reason = "Upgrading"
		agentCond.Message = fmt.Sprintf("%d of %d nodes on %s", agentUpdated, total, cv.Spec.AgentVersion)
	}
	meta.SetStatusCondition(&cv.Status.Conditions, agentCond)

	k8sCond := metav1.Condition{
		Type:               cctlv1alpha1.ClusterVersionKubernetesReady,
		Status:             metav1.ConditionTrue,
		Reason:             "UpToDate",
		ObservedGeneration: cv.Generation,
	}
	switch {
	case skewErr != nil:
		k8sCond.Status = metav1.ConditionFalse
		k8sCond.Reason = "InvalidVersion"
		k8sCond.Message = skewErr.Error()
	case k8sUpdated < total:
		k8sCond.Status = metav1.ConditionFalse
		k8sCond.Reason = "Upgrading"
		k8sCond.Message = fmt.Sprintf("%d of %d nodes on %s", k8sUpdated, total, cv.Spec.KubernetesVersion)
	}
	meta.SetStatusCondition(&cv.Status.Conditions, k8sCond)
}

func validateK8sUpgrade(nodes []corev1.Node, target string) error {
	want, err := version.ParseSemantic(target)
	if err != nil {
		return err
	}
	for i := range nodes {
		cur, err := version.ParseSemantic(nodes[i].Status.NodeInfo.KubeletVersion)
		if err != nil {
			return err
		}
		if want.LessThan(cur) {
			return fmt.Errorf("cannot downgrade %s from %s to %s", nodes[i].Name, cur, target)
		}
		if want.Major() != cur.Major() || want.Minor() > cur.Minor()+1 {
			return fmt.Errorf("cannot skip minor versions on %s (%s -> %s)", nodes[i].Name, cur, target)
		}
	}
	return nil
}

func (r *UpgradeReconciler) patchNode(
	ctx context.Context,
	node *corev1.Node,
	mutate func(*corev1.Node),
) error {
	orig := node.DeepCopy()
	mutate(node)
	return r.Client.Patch(ctx, node, client.MergeFrom(orig))
}

func (r *UpgradeReconciler) patchStatus(
	ctx context.Context,
	orig, cv *cctlv1alpha1.ClusterVersion,
) error {
	if equality.Semantic.DeepEqual(orig.Status, cv.Status) {
		return nil
	}
	return client.IgnoreNotFound(r.Client.Status().Patch(ctx, cv, client.MergeFrom(orig)))
}

func isControlPlane(node *corev1.Node) bool {
	_, ok := node.Labels[_controlPlaneLabel]
	return ok
}

func anyControlPlaneAt(nodes []corev1.Node, version string) bool {
	for i := range nodes {
		if isControlPlane(&nodes[i]) && nodes[i].Status.NodeInfo.KubeletVersion == version {
			return true
		}
	}
	return false
}
