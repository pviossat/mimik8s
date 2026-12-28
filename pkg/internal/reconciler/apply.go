package reconciler

import (
	"fmt"
	"slices"

	"k8s.io/klog/v2"

	"github.com/pviossat/mimik8s/pkg/internal/apis/config"
	"github.com/pviossat/mimik8s/pkg/internal/manifests"
	"github.com/pviossat/mimik8s/pkg/internal/podpatch"
)

// apply makes cur the desired state, and queues the objects that changed. It
// returns an InvalidError if a running mimik8s cannot switch to cur.
func (r *Reconciler) apply(cur *manifests.Manifests) error {
	old := r.state.Load()
	d := manifests.Compare(old, cur)
	if d.NodeRenamed {
		return &manifests.InvalidError{Hash: cur.Hash, Issues: config.Issues{{
			Message: fmt.Sprintf("node rename %s -> %s is not supported, restart mimik8s to switch nodes", old.Node.Name, cur.Node.Name),
		}}}
	}
	r.state.Store(cur)
	if d.Empty() {
		// If syncs of the previous version are still pending, "applied" is logged when
		// they complete.
		if r.progress.start(cur.Hash, nil) {
			klog.Infof("manifests %s: unchanged", cur.Hash)
		}
		return nil
	}
	klog.Infof("manifests %s: loaded, changed: %s", cur.Hash, d)
	r.warned.Clear() // log the warnings again if they still apply

	for _, key := range d.PodsRecreate {
		ns, name := manifests.SplitPodKey(key)
		if live, err := r.pods.Pods(ns).Get(name); err == nil && !podpatch.IsOwned(live) {
			klog.Warningf("pod %s was not created by mimik8s and a node cannot update it: spec and labels change ignored, only the annotations, the finalizers and the status are applied", key)
		}
	}

	var nodes []string
	if d.NodeMeta || d.NodeStatus {
		nodes = append(nodes, r.nodeName)
	}
	pods := slices.Concat(d.PodsRemoved, d.PodsAdded, d.PodsRecreate, d.PodsPatch)
	if d.PodPatches {
		// A changed patch can affect any pod on the node: a pod that matches now, or
		// one that matched before.
		pods = append(pods, r.podKeys()...)
	}
	if r.progress.start(cur.Hash, slices.Concat(nodes, pods)) {
		klog.Infof("manifests %s: applied", cur.Hash)
	}
	for _, key := range nodes {
		r.nodeQueue.Add(key)
	}
	for _, key := range pods {
		r.podQueue.Add(key)
	}
	return nil
}
