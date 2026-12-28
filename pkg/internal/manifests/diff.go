package manifests

import (
	"reflect"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Diff describes the changes between two versions of the manifests. The pod
// lists hold sorted ns/name keys.
type Diff struct {
	NodeRenamed  bool
	NodeMeta     bool // labels, annotations or spec
	NodeStatus   bool
	metrics      bool
	PodPatches   bool
	PodsAdded    []string
	PodsRemoved  []string
	PodsRecreate []string // spec or labels changed: a node cannot update them, so the pods are recreated
	PodsPatch    []string // annotations, finalizers or status changed: patched in place
}

func (d Diff) Empty() bool {
	return !d.NodeRenamed && !d.NodeMeta && !d.NodeStatus && !d.metrics && !d.PodPatches &&
		len(d.PodsAdded)+len(d.PodsRemoved)+len(d.PodsRecreate)+len(d.PodsPatch) == 0
}

func (d Diff) String() string {
	var parts []string
	flag := func(on bool, s string) {
		if on {
			parts = append(parts, s)
		}
	}
	list := func(keys []string, s string) {
		if len(keys) > 0 {
			parts = append(parts, s+" "+strings.Join(keys, ","))
		}
	}
	flag(d.NodeRenamed, "node renamed")
	flag(d.NodeMeta, "node metadata/spec")
	flag(d.NodeStatus, "node status")
	flag(d.metrics, "metrics")
	flag(d.PodPatches, "pod patches")
	list(d.PodsAdded, "pods added")
	list(d.PodsRemoved, "pods removed")
	list(d.PodsRecreate, "pod spec/labels")
	list(d.PodsPatch, "pod annotations/finalizers/status")
	return strings.Join(parts, "; ")
}

func metaChanged(a, b metav1.ObjectMeta) bool {
	return !equality.Semantic.DeepEqual(a.Labels, b.Labels) ||
		!equality.Semantic.DeepEqual(a.Annotations, b.Annotations) ||
		!equality.Semantic.DeepEqual(a.Finalizers, b.Finalizers)
}

func Compare(old, cur *Manifests) Diff {
	var d Diff
	if old.Node.Name != cur.Node.Name {
		d.NodeRenamed = true
		return d
	}
	d.NodeMeta = metaChanged(old.Node.ObjectMeta, cur.Node.ObjectMeta) ||
		!equality.Semantic.DeepEqual(old.Node.Spec, cur.Node.Spec) ||
		!equality.Semantic.DeepEqual(old.Unschedulable, cur.Unschedulable)
	d.NodeStatus = !equality.Semantic.DeepEqual(old.Node.Status, cur.Node.Status)
	d.metrics = !equality.Semantic.DeepEqual(old.NodeUsage, cur.NodeUsage) ||
		!equality.Semantic.DeepEqual(old.PodMetrics, cur.PodMetrics)

	d.PodPatches = !equalPodPatches(old.PodPatches, cur.PodPatches)

	for key, c := range cur.Desired {
		o, ok := old.Desired[key]
		switch {
		case !ok:
			d.PodsAdded = append(d.PodsAdded, key)
		case o.Hash != c.Hash: // as the reconciler decides it
			// Recreating the pod also applies its other changes.
			d.PodsRecreate = append(d.PodsRecreate, key)
		case metaChanged(o.Pod.ObjectMeta, c.Pod.ObjectMeta) ||
			!reflect.DeepEqual(o.Patch.Status, c.Patch.Status): // unlike Pod.Status, distinguishes ready: false from an omitted field
			d.PodsPatch = append(d.PodsPatch, key)
		}
	}
	for key := range old.Desired {
		if _, ok := cur.Desired[key]; !ok {
			d.PodsRemoved = append(d.PodsRemoved, key)
		}
	}
	for _, s := range [][]string{d.PodsAdded, d.PodsRemoved, d.PodsRecreate, d.PodsPatch} {
		slices.Sort(s)
	}
	return d
}
