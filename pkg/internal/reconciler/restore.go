package reconciler

import (
	"context"
	"errors"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"

	"github.com/pviossat/mimik8s/pkg/internal/annotations"
	"github.com/pviossat/mimik8s/pkg/internal/applied"
	"github.com/pviossat/mimik8s/pkg/internal/nodepatch"
	"github.com/pviossat/mimik8s/pkg/internal/podpatch"
)

// Restore deletes the objects that mimik8s created, and undoes its changes to
// the other objects, such as a finalizer that would block the deletion of a pod
// forever. A node that mimik8s created is cordoned and drained, not deleted:
// Kubernetes does not let a node delete itself. The node is restored last,
// because the other objects depend on it.
//
// No sync may run at the same time, so call Restore only after Run has
// returned. If an operation fails, the annotations stay on the object, and the
// next run handles it.
func (r *Reconciler) Restore(ctx context.Context) error {
	return errors.Join(r.restorePods(ctx), r.restoreLease(ctx), r.restoreNode(ctx))
}

func (r *Reconciler) restorePods(ctx context.Context) error {
	pods, err := r.cs.CoreV1().Pods(metav1.NamespaceAll).List(ctx, metav1.ListOptions{
		FieldSelector: fields.OneTermEqualSelector("spec.nodeName", r.nodeName).String(),
	})
	if err != nil {
		return fmt.Errorf("list pods of node %s: %w", r.nodeName, err)
	}
	var errs []error
	for i := range pods.Items {
		pod := &pods.Items[i]
		var err error
		switch {
		case podpatch.IsOwned(pod):
			_, err = r.deleteOwnedPod(ctx, pod)
		case applied.Changed(pod):
			err = r.restorePod(ctx, pod)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("pod %s: %w", podKey(pod), err))
		}
	}
	return errors.Join(errs...)
}

// restorePod restores the previous metadata and status of an adopted pod.
func (r *Reconciler) restorePod(ctx context.Context, pod *corev1.Pod) error {
	if podpatch.RecordLost(pod) {
		r.warnLostRecord("pod " + podKey(pod))
	}
	patch, err := podpatch.RestoreBody(pod)
	if err != nil {
		return fmt.Errorf("compute the patch: %w", err)
	}
	_, err = r.cs.CoreV1().Pods(pod.Namespace).Patch(ctx, pod.Name, types.StrategicMergePatchType, patch, metav1.PatchOptions{}, "status")
	if apierrors.IsNotFound(err) {
		return nil
	} else if err != nil {
		return err
	}
	klog.Infof("Pod %s restored", podKey(pod))
	return nil
}

// restoreLease deletes the lease if mimik8s created it. Otherwise, it only
// removes the Managed annotation: the previous holder renews the lease if it is
// still running.
func (r *Reconciler) restoreLease(ctx context.Context) error {
	leases := r.cs.CoordinationV1().Leases(corev1.NamespaceNodeLease)
	lease, err := leases.Get(ctx, r.nodeName, metav1.GetOptions{})
	switch {
	case err != nil:
	case annotations.IsOwned(lease):
		err = leases.Delete(ctx, lease.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &lease.UID}})
	case annotations.IsAdopted(lease):
		patch := fmt.Sprintf(`{"metadata":{"annotations":{%q:null}}}`, annotations.Managed)
		_, err = leases.Patch(ctx, lease.Name, types.MergePatchType, []byte(patch), metav1.PatchOptions{})
	}
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("restore lease %s: %w", r.nodeName, err)
	}
	return nil
}

func (r *Reconciler) restoreNode(ctx context.Context) error {
	node, err := r.cs.CoreV1().Nodes().Get(ctx, r.nodeName, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	} else if err != nil {
		return fmt.Errorf("get node %s: %w", r.nodeName, err)
	}

	if annotations.IsOwned(node) {
		return r.cleanOwnedNode(ctx, node)
	}

	// Undo the changes of an adopted node.
	if applied.Changed(node) {
		if nodepatch.RecordLost(node) {
			r.warnLostRecord("node " + node.Name)
		}
		patch, err := nodepatch.RestoreBody(node, nodepatch.Options{AsNode: r.asNode})
		if err != nil {
			return fmt.Errorf("compute node patch: %w", err)
		}
		if node, _, err = r.patchNode(ctx, node, patch); err != nil {
			return fmt.Errorf("restore node: %w", err)
		}
		if err := r.patchNodeStatus(ctx, node, corev1.NodeStatus{}); err != nil {
			return err
		}
		klog.Infof("Node %s restored", r.nodeName)
	}
	return nil
}

// cleanOwnedNode cordons and drains a node that mimik8s created, and removes
// the annotations of mimik8s. The node is kept: Kubernetes does not let a node
// delete itself, and a cordoned, empty node can be inspected or deleted by an
// administrator.
func (r *Reconciler) cleanOwnedNode(ctx context.Context, node *corev1.Node) error {
	// Cordon the node and remove the annotations of mimik8s in one patch.
	patch := fmt.Sprintf(`{"metadata":{"annotations":{%q:null,%q:null}},"spec":{"unschedulable":true}}`,
		annotations.Managed, annotations.Applied)
	if _, _, err := r.patchNode(ctx, node, []byte(patch)); err != nil {
		return fmt.Errorf("cordon node %s: %w", node.Name, err)
	}
	klog.Infof("Node %s cordoned", node.Name)

	// Drain the node: delete the pods that remain on it, except the mirror pods
	// of other actors, as kubectl drain does.
	pods, err := r.cs.CoreV1().Pods(metav1.NamespaceAll).List(ctx, metav1.ListOptions{
		FieldSelector: fields.OneTermEqualSelector("spec.nodeName", r.nodeName).String(),
	})
	if err != nil {
		return fmt.Errorf("list pods of node %s: %w", r.nodeName, err)
	}
	var errs []error
	for i := range pods.Items {
		pod := &pods.Items[i]
		if _, mirror := pod.Annotations[annotations.Mirror]; mirror {
			continue
		}
		held, err := r.deletePod(ctx, pod)
		if err != nil {
			errs = append(errs, fmt.Errorf("pod %s: %w", podKey(pod), err))
		} else if held {
			klog.Warningf("Pod %s is held Terminating by finalizers %v", podKey(pod), pod.Finalizers)
		}
	}
	return errors.Join(errs...)
}
