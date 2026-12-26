package controller

import (
	"context"

	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// drainNode cordons node and evicts all non-static, non-DaemonSet pods on it.
// It returns true once no evictable pods remain.
func drainNode(ctx context.Context, c client.Client, apiReader client.Reader, node *corev1.Node) (bool, error) {
	if !node.Spec.Unschedulable {
		orig := node.DeepCopy()
		node.Spec.Unschedulable = true
		if err := c.Patch(ctx, node, client.MergeFrom(orig)); err != nil {
			return false, err
		}
	}

	var pods corev1.PodList
	if err := apiReader.List(ctx, &pods, client.MatchingFields{"spec.nodeName": node.Name}); err != nil {
		return false, err
	}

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
		err := c.SubResource("eviction").Create(ctx, pod, eviction)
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
