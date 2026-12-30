// Package nodepatch builds the requests that mimik8s sends to nodes and
// nodes/status. It applies the EmulatedNode to the node, records the previous
// values, and undoes the changes.
package nodepatch

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/pviossat/mimik8s/pkg/internal/annotations"
	"github.com/pviossat/mimik8s/pkg/internal/applied"
)

// nodeRecord holds the changes that mimik8s made to the node. Each entry holds
// the value to restore, or null if the entry must be removed. The metadata and
// the spec are patched through nodes, and the status through nodes/status. Each
// patch updates only its own part of the record.
type nodeRecord struct {
	Labels      map[string]*string `json:"labels,omitempty"`
	Annotations map[string]*string `json:"annotations,omitempty"`
	Finalizers  []string           `json:"finalizers,omitempty"`
	// Unschedulable is the previous value, or nil if the manifest does not set the
	// field.
	Unschedulable *bool         `json:"unschedulable,omitempty"`
	Status        *statusRecord `json:"status,omitempty"`
}

// statusRecord holds the status fields that mimik8s set on the node.
type statusRecord struct {
	// Fields holds the fields that are replaced as a whole.
	Fields map[string]any `json:"fields,omitempty"`
	// Entries holds the entries of keyedFields, and the conditions by type.
	Entries map[string]map[string]any `json:"entries,omitempty"`
}

func RecordLost(node *corev1.Node) bool { return applied.Lost[nodeRecord](node) }

// specPatch returns the spec fields to patch on the live node, and a warning
// for each manifest field that cannot be applied. These fields can be set only
// once. They are not recorded, because they cannot be undone.
func specPatch(live *corev1.Node, want, prev corev1.NodeSpec) (patch map[string]any, warnings []string) {
	patch = map[string]any{}

	// Ignore the taints that are in neither manifest: Kubernetes or another actor
	// added them.
	has := func(taints []corev1.Taint, t corev1.Taint) bool {
		return slices.ContainsFunc(taints, func(o corev1.Taint) bool {
			return o.Key == t.Key && o.Value == t.Value && o.Effect == t.Effect
		})
	}
	missing := slices.ContainsFunc(want.Taints, func(t corev1.Taint) bool { return !has(live.Spec.Taints, t) })
	stale := slices.ContainsFunc(prev.Taints, func(t corev1.Taint) bool { return !has(want.Taints, t) && has(live.Spec.Taints, t) })
	if missing || stale {
		warnings = append(warnings, "taints differ from the node and are applied only when it is created")
	}

	switch {
	case want.ProviderID == live.Spec.ProviderID:
	case live.Spec.ProviderID == "":
		patch["providerID"] = want.ProviderID
	case want.ProviderID != "" || prev.ProviderID != "":
		warnings = append(warnings, fmt.Sprintf("providerID is already %q and cannot change", live.Spec.ProviderID))
	}

	switch {
	case slices.Equal(want.PodCIDRs, live.Spec.PodCIDRs):
	case len(live.Spec.PodCIDRs) == 0:
		patch["podCIDR"] = want.PodCIDR
		patch["podCIDRs"] = want.PodCIDRs
	case len(want.PodCIDRs) > 0 || len(prev.PodCIDRs) > 0:
		warnings = append(warnings, fmt.Sprintf("podCIDRs are already %v and cannot change", live.Spec.PodCIDRs))
	}

	if w := otherFields(want); !equality.Semantic.DeepEqual(w, corev1.NodeSpec{}) && !equality.Semantic.DeepEqual(w, otherFields(live.Spec)) {
		warnings = append(warnings, "other spec fields differ from the node and are applied only when it is created")
	}
	return patch, warnings
}

// otherFields returns the spec without the fields that mimik8s handles on a live
// node.
func otherFields(spec corev1.NodeSpec) corev1.NodeSpec {
	spec.Taints, spec.Unschedulable, spec.ProviderID = nil, false, ""
	spec.PodCIDR, spec.PodCIDRs = "", nil
	return spec
}

// Options describes the node and the credentials of the run.
type Options struct {
	// Owned reports whether mimik8s created the node, even if the live node is no
	// longer marked as owned.
	Owned bool
	// AsNode reports whether the credentials belong to the node, so that
	// NodeRestriction applies.
	AsNode bool
}

// PatchBody returns the body to send to nodes. It applies the metadata and the
// spec of want, undoes the applied changes that are no longer wanted, and
// updates the record. unschedulable is nil if the manifest does not set the
// field. prev is the spec that was last applied, or empty if it is unknown.
func PatchBody(live, want *corev1.Node, unschedulable *bool, prev corev1.NodeSpec, opts Options) (patch []byte, warnings []string, err error) {
	spec, warnings := specPatch(live, want.Spec, prev)
	annots := map[string]any{}
	tag := annotations.Adopted
	if opts.Owned || annotations.IsOwned(live) {
		tag = annotations.Owned
	} else if !applied.Changed(live) {
		// Write the record even if it is empty: a missing record on an adopted node
		// means that the record was lost.
		annots[annotations.Applied] = "{}"
	}
	if live.Annotations[annotations.Managed] != tag {
		annots[annotations.Managed] = tag
	}
	patch, err = nodeBody(live, want.ObjectMeta, unschedulable, annots, spec, opts.AsNode)
	return patch, warnings, err
}

// RestoreBody returns the body to send to nodes to undo the changes of
// PatchBody.
func RestoreBody(live *corev1.Node, opts Options) ([]byte, error) {
	annots := map[string]any{}
	if _, ok := live.Annotations[annotations.Managed]; ok && !annotations.IsOwned(live) {
		annots[annotations.Managed] = nil
	}
	return nodeBody(live, metav1.ObjectMeta{}, nil, annots, map[string]any{}, opts.AsNode)
}

// nodeBody returns the patch that converts the live node to the wanted state.
// It adds its changes to annots and spec.
func nodeBody(live *corev1.Node, want metav1.ObjectMeta, unschedulable *bool, annots, spec map[string]any, asNode bool) ([]byte, error) {
	old := applied.Read[nodeRecord](live)
	next := nodeRecord{Status: old.Status}

	// A run with other credentials may have set labels that a node cannot change.
	// Keep them in the record, but not in the patch, because they would make the
	// whole request fail.
	kept := map[string]*string{}
	if asNode {
		for k, prev := range old.Labels {
			if RestrictedLabel(k) {
				kept[k] = prev
				delete(old.Labels, k)
			}
		}
	}
	var labels, changed map[string]any
	labels, next.Labels = applied.MapChanges(live.Labels, want.Labels, old.Labels)
	maps.Copy(next.Labels, kept)
	changed, next.Annotations = applied.MapChanges(live.Annotations, want.Annotations, old.Annotations)
	maps.Copy(annots, changed)
	var add, remove []string
	add, remove, next.Finalizers = applied.FinalizerChanges(live, applied.SortedSet(want.Finalizers), old.Finalizers)

	cordon := unschedulable
	if unschedulable != nil {
		next.Unschedulable = cmp.Or(old.Unschedulable, &live.Spec.Unschedulable)
	} else {
		cordon = old.Unschedulable
	}
	if cordon != nil && *cordon != live.Spec.Unschedulable {
		spec["unschedulable"] = *cordon
	}

	if err := applied.Set(annots, live, next); err != nil {
		return nil, err
	}
	body := map[string]any{}
	if meta := applied.MetaPatch(labels, annots, add, remove); len(meta) > 0 {
		body["metadata"] = meta
	}
	if len(spec) > 0 {
		body["spec"] = spec
	}
	return json.Marshal(body)
}

// NewNode returns the node to create, with the record of its metadata and
// its spec. The status is applied in a later request.
func NewNode(node *corev1.Node, unschedulable *bool) (*corev1.Node, error) {
	body := node.DeepCopy()
	body.ResourceVersion = ""
	body.Status = corev1.NodeStatus{}

	var rec nodeRecord
	_, rec.Labels = applied.MapChanges(nil, body.Labels, nil)
	_, rec.Annotations = applied.MapChanges(nil, body.Annotations, nil)
	rec.Finalizers = applied.SortedSet(body.Finalizers)
	if unschedulable != nil {
		rec.Unschedulable = new(false)
	}
	raw, err := json.Marshal(rec)
	if err != nil {
		return nil, err
	}
	annotations.SetOwned(&body.ObjectMeta)
	if string(raw) != "{}" {
		body.Annotations[annotations.Applied] = string(raw)
	}
	return body, nil
}
