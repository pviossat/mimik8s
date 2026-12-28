package reconciler

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"

	"github.com/pviossat/mimik8s/pkg/internal/annotations"
	"github.com/pviossat/mimik8s/pkg/internal/manifests"
	"github.com/pviossat/mimik8s/pkg/internal/nodepatch"
	"github.com/pviossat/mimik8s/pkg/internal/version"
)

// syncNode converges the node to the manifest. It creates the node if it is
// missing, and applies the metadata, the spec and the status that differ from
// the manifest.
func (r *Reconciler) syncNode(ctx context.Context, name string) error {
	m := r.state.Load()
	known := r.currentNode()

	var live *corev1.Node
	var err error
	if known != nil { // the cache is empty before the first sync
		live, err = r.nodes.Get(name)
	}
	created := false
	if known == nil || apierrors.IsNotFound(err) {
		if known != nil {
			klog.Infof("node %s deleted externally, recreating", name)
		}
		live, created, err = r.createNode(ctx, m)
	}
	if err != nil {
		return err
	}

	if created {
		r.nodeSpec = m.Node.Spec
	} else if known == nil || known.UID != live.UID {
		r.nodeSpec = corev1.NodeSpec{}
	}
	sameNode := known != nil && known.UID == live.UID
	r.nodeOwned = annotations.IsOwned(live) || sameNode && r.nodeOwned
	r.mu.Lock()
	r.node = live
	r.mu.Unlock()
	if known != nil && known.UID != live.UID {
		// The mirror pods still refer to the previous node.
		r.enqueuePods()
	}

	if live, err = r.applyNodeMeta(ctx, m, live); err != nil {
		return err
	}
	return r.applyNodeStatus(ctx, m, live)
}

// createNode adopts the node if it already exists.
func (r *Reconciler) createNode(ctx context.Context, m *manifests.Manifests) (node *corev1.Node, created bool, err error) {
	body, err := nodepatch.NewNode(m.Node, m.Unschedulable)
	if err != nil {
		return nil, false, fmt.Errorf("build node: %w", err)
	}

	node, err = r.cs.CoreV1().Nodes().Create(ctx, body, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		node, err = r.cs.CoreV1().Nodes().Get(ctx, r.nodeName, metav1.GetOptions{})
		if err != nil {
			return nil, false, fmt.Errorf("get existing node: %w", err)
		}
		klog.Infof("Node %s already exists", node.Name)
		return node, false, nil
	} else if err != nil {
		return nil, false, fmt.Errorf("create node: %w", err)
	}
	klog.Infof("Node %s created", node.Name)
	return node, true, nil
}

func (r *Reconciler) applyNodeMeta(ctx context.Context, m *manifests.Manifests, live *corev1.Node) (*corev1.Node, error) {
	if nodepatch.RecordLost(live) {
		r.warnLostRecord("node " + live.Name)
	}
	patch, warnings, err := nodepatch.PatchBody(live, m.Node, m.Unschedulable, r.nodeSpec,
		nodepatch.Options{Owned: r.nodeOwned, AsNode: r.asNode})
	if err != nil {
		return nil, fmt.Errorf("compute node patch: %w", err)
	}
	live, changed, err := r.patchNode(ctx, live, patch)
	if err != nil {
		return nil, fmt.Errorf("patch node: %w", err)
	}
	if changed {
		klog.Infof("Node %s metadata/spec updated", live.Name)
	}
	for _, w := range warnings {
		r.warnOnce(fmt.Sprintf("node %s: %s", live.Name, w))
	}
	r.nodeSpec = m.Node.Spec
	return live, nil
}

func (r *Reconciler) applyNodeStatus(ctx context.Context, m *manifests.Manifests, live *corev1.Node) error {
	r.mu.Lock()
	beat := r.beat
	r.mu.Unlock()

	want := m.Node.Status.DeepCopy()
	want.Conditions = nodepatch.Conditions(beat, want.Conditions, live.Status.Conditions)
	want.NodeInfo.KubeletVersion = "mimik8s-" + version.String()
	if want.DaemonEndpoints.KubeletEndpoint.Port == 0 {
		want.DaemonEndpoints.KubeletEndpoint.Port = r.port
	}
	return r.patchNodeStatus(ctx, live, *want)
}

func (r *Reconciler) patchNodeStatus(ctx context.Context, live *corev1.Node, want corev1.NodeStatus) error {
	patch, err := nodepatch.StatusBody(live, want)
	if err != nil {
		return fmt.Errorf("compute node status patch: %w", err)
	}
	_, changed, err := r.patchNode(ctx, live, patch, "status")
	if err != nil {
		return fmt.Errorf("patch node status: %w", err)
	}
	if changed {
		klog.V(4).Infof("Node %s status patched", live.Name)
	} else {
		klog.V(4).Infof("Node %s status in sync", live.Name)
	}
	return nil
}

// patchNode sends a patch, unless it changes nothing. after is the resulting
// node.
func (r *Reconciler) patchNode(ctx context.Context, live *corev1.Node, patch []byte, subresources ...string) (after *corev1.Node, changed bool, err error) {
	if same, err := isNoop(live, patch); err != nil || same {
		return live, false, err
	}
	after, err = r.cs.CoreV1().Nodes().Patch(ctx, live.Name, types.StrategicMergePatchType, patch, metav1.PatchOptions{}, subresources...)
	return after, err == nil, err
}

func nodeOwner(node *corev1.Node) metav1.OwnerReference {
	return metav1.OwnerReference{APIVersion: "v1", Kind: "Node", Name: node.Name, UID: node.UID}
}
