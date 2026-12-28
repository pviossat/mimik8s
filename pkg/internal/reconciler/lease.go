package reconciler

import (
	"context"
	"fmt"
	"time"

	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"

	"github.com/pviossat/mimik8s/pkg/internal/annotations"
)

// leaseDurationSeconds is the default value of a kubelet.
const leaseDurationSeconds = 40

func (r *Reconciler) keepLease(ctx context.Context) {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	for {
		if err := renewLease(ctx, r.cs, r.currentNode()); err != nil && ctx.Err() == nil {
			klog.Errorf("renew lease: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func renewLease(ctx context.Context, cs kubernetes.Interface, node *corev1.Node) error {
	leases := cs.CoordinationV1().Leases(corev1.NamespaceNodeLease)
	lease, err := leases.Get(ctx, node.Name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		lease = &coordinationv1.Lease{ObjectMeta: metav1.ObjectMeta{Name: node.Name, Namespace: corev1.NamespaceNodeLease}}
		annotations.SetOwned(&lease.ObjectMeta)
		setLease(lease, node)
		if _, err := leases.Create(ctx, lease, metav1.CreateOptions{}); err != nil {
			return fmt.Errorf("create lease: %w", err)
		}
		klog.Infof("Lease for %s created", node.Name)
		return nil
	} else if err != nil {
		return err
	}
	if !annotations.IsOwned(lease) {
		metav1.SetMetaDataAnnotation(&lease.ObjectMeta, annotations.Managed, annotations.Adopted)
	}
	setLease(lease, node)
	if _, err := leases.Update(ctx, lease, metav1.UpdateOptions{}); err != nil {
		return err
	}
	klog.V(2).Infof("Lease for %s renewed", node.Name)
	return nil
}

func setLease(lease *coordinationv1.Lease, node *corev1.Node) {
	now := metav1.NowMicro()
	duration := int32(leaseDurationSeconds)
	lease.Spec.HolderIdentity = &node.Name
	lease.Spec.LeaseDurationSeconds = &duration
	lease.Spec.RenewTime = &now
	lease.OwnerReferences = []metav1.OwnerReference{nodeOwner(node)}
}
