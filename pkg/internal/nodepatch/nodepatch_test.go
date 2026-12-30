package nodepatch

import (
	"encoding/json"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/strategicpatch"

	"github.com/pviossat/mimik8s/pkg/internal/annotations"
	"github.com/pviossat/mimik8s/pkg/internal/applied"
	"github.com/pviossat/mimik8s/pkg/internal/testutil"
)

// desired is the node of the manifests.
type desired struct {
	*corev1.Node
	unschedulable *bool
}

func testDesired() *desired { return &desired{Node: testutil.Node()} }

func (d *desired) patch(live *corev1.Node, prev corev1.NodeSpec, opts Options) ([]byte, []string, error) {
	return PatchBody(live, d.Node, d.unschedulable, prev, opts)
}

func TestPatchBody(t *testing.T) {
	yes, no := true, false
	a := corev1.Taint{Key: "a", Effect: corev1.TaintEffectNoSchedule}
	b := corev1.Taint{Key: "b", Effect: corev1.TaintEffectNoSchedule}
	notReady := corev1.Taint{Key: corev1.TaintNodeNotReady, Effect: corev1.TaintEffectNoSchedule}

	tests := []struct {
		name     string
		old, cur func(m *desired)
		live     corev1.NodeSpec
		want     string
		warning  string
	}{
		{name: "kubernetes taints are ignored", live: corev1.NodeSpec{Taints: []corev1.Taint{notReady}}, want: `{}`},
		{name: "taint in sync", cur: func(m *desired) { m.Spec.Taints = []corev1.Taint{a} },
			live: corev1.NodeSpec{Taints: []corev1.Taint{notReady, a}}, want: `{}`},
		{name: "taint added", cur: func(m *desired) { m.Spec.Taints = []corev1.Taint{a, b} },
			live: corev1.NodeSpec{Taints: []corev1.Taint{a}}, want: `{}`, warning: "taints differ"},
		{name: "taint removed", old: func(m *desired) { m.Spec.Taints = []corev1.Taint{a} },
			live: corev1.NodeSpec{Taints: []corev1.Taint{a}}, want: `{}`, warning: "taints differ"},
		{name: "cordon kept when unmanaged", live: corev1.NodeSpec{Unschedulable: true}, want: `{}`},
		{name: "cordon", cur: func(m *desired) { m.unschedulable = &yes }, want: `{"spec":{"unschedulable":true}}`},
		{name: "uncordon", cur: func(m *desired) { m.unschedulable = &no },
			live: corev1.NodeSpec{Unschedulable: true}, want: `{"spec":{"unschedulable":false}}`},
		{name: "providerID filled in", cur: func(m *desired) { m.Spec.ProviderID = "p://1" }, want: `{"spec":{"providerID":"p://1"}}`},
		{name: "providerID changed", cur: func(m *desired) { m.Spec.ProviderID = "p://2" },
			live: corev1.NodeSpec{ProviderID: "p://1"}, want: `{}`, warning: "providerID is already"},
		{name: "providerID set by another actor", live: corev1.NodeSpec{ProviderID: "p://1"}, want: `{}`},
		{name: "podCIDRs filled in", cur: func(m *desired) {
			m.Spec.PodCIDR = "10.1.0.0/24"
			m.Spec.PodCIDRs = []string{"10.1.0.0/24"}
		},
			want: `{"spec":{"podCIDR":"10.1.0.0/24","podCIDRs":["10.1.0.0/24"]}}`},
		{name: "podCIDRs changed", cur: func(m *desired) { m.Spec.PodCIDRs = []string{"10.2.0.0/24"} },
			live: corev1.NodeSpec{PodCIDRs: []string{"10.1.0.0/24"}}, want: `{}`, warning: "podCIDRs are already"},
		{name: "other field differs", cur: func(m *desired) { m.Spec.DoNotUseExternalID = "x" }, want: `{}`, warning: "other spec fields differ"},
		{name: "other field in sync", cur: func(m *desired) { m.Spec.DoNotUseExternalID = "x" },
			live: corev1.NodeSpec{DoNotUseExternalID: "x"}, want: `{}`},
		{name: "other field set by another actor", live: corev1.NodeSpec{DoNotUseExternalID: "x"}, want: `{}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old, cur := testDesired(), testDesired()
			if tt.old != nil {
				tt.old(old)
			}
			if tt.cur != nil {
				tt.cur(cur)
			}
			live, err := NewNode(old.Node, old.unschedulable)
			if err != nil {
				t.Fatal(err)
			}
			live.Spec = tt.live
			live.Status.NodeInfo.KubeletVersion = "v1"
			live.Status.DaemonEndpoints.KubeletEndpoint.Port = 1
			patch, warnings, err := cur.patch(live, old.Spec, Options{})
			if err != nil {
				t.Fatal(err)
			}
			var body map[string]any
			if err := json.Unmarshal(patch, &body); err != nil {
				t.Fatal(err)
			}
			if cur.unschedulable != nil {
				delete(body, "metadata") // the record, which TestMetaApplyAndRestore covers
			}
			if patch, err = json.Marshal(body); err != nil {
				t.Fatal(err)
			}
			if string(patch) != tt.want {
				t.Errorf("patch = %s, want %s", patch, tt.want)
			}
			got := strings.Join(warnings, "\n")
			if (tt.warning == "") != (got == "") || !strings.Contains(got, tt.warning) {
				t.Errorf("warnings = %q, want %q", got, tt.warning)
			}
		})
	}
}

// mergeNode applies a patch, as the API server does.
func mergeNode(t *testing.T, live *corev1.Node, patch []byte) *corev1.Node {
	t.Helper()
	raw, err := json.Marshal(live)
	if err != nil {
		t.Fatal(err)
	}
	merged, err := strategicpatch.StrategicMergePatch(raw, patch, corev1.Node{})
	if err != nil {
		t.Fatalf("%v in %s", err, patch)
	}
	var out corev1.Node
	if err := json.Unmarshal(merged, &out); err != nil {
		t.Fatal(err)
	}
	return &out
}

func TestMetaApplyAndRestore(t *testing.T) {
	yes := true
	orig := &corev1.Node{ObjectMeta: metav1.ObjectMeta{
		Name:        "n",
		Labels:      map[string]string{"k": "before", "ext": "keep"},
		Annotations: map[string]string{"ext": "keep"},
		Finalizers:  []string{"theirs"},
	}}
	m := testDesired()
	m.Labels = map[string]string{"k": "v", "new": "1"}
	m.Annotations = map[string]string{"a": "1"}
	m.Finalizers = []string{"ours", "theirs"}
	m.unschedulable = &yes
	apply := func(live *corev1.Node, m *desired) *corev1.Node {
		t.Helper()
		patch, _, err := m.patch(live, m.Spec, Options{})
		if err != nil {
			t.Fatal(err)
		}
		out := mergeNode(t, live, patch)
		if again, _, err := m.patch(out, m.Spec, Options{}); err != nil || string(again) != "{}" {
			t.Errorf("a node in sync gets the patch %s (%v)", again, err)
		}
		return out
	}
	undo := func(live *corev1.Node) *corev1.Node {
		t.Helper()
		patch, err := RestoreBody(live, Options{})
		if err != nil {
			t.Fatal(err)
		}
		return mergeNode(t, live, patch)
	}

	got := apply(orig, m)
	if got.Labels["k"] != "v" || got.Labels["new"] != "1" || got.Annotations["a"] != "1" || len(got.Finalizers) != 2 || !got.Spec.Unschedulable {
		t.Errorf("not applied: %+v", got)
	}
	if annotations.IsOwned(got) {
		t.Error("an adopted node is tagged as owned")
	}
	// The status patch does not change the other part of the record.
	withStatus := patchStatus(t, patchStatus(t, got, fullStatus()), corev1.NodeStatus{})
	for _, live := range []*corev1.Node{got, withStatus} {
		if u := undo(live); !equality.Semantic.DeepEqual(u.ObjectMeta, orig.ObjectMeta) || u.Spec.Unschedulable {
			t.Errorf("undone = %+v, want %+v", u.ObjectMeta, orig.ObjectMeta)
		}
	}

	// The fields are removed from the manifest, possibly while mimik8s is stopped.
	less := testDesired()
	less.Labels = nil
	if got = apply(got, less); got.Labels["k"] != "before" || got.Labels["new"] != "" || got.Annotations["a"] != "" || got.Spec.Unschedulable {
		t.Errorf("not removed: %+v", got)
	}

	// A node that mimik8s created keeps its Managed annotation, so that the next
	// run can delete it.
	created, err := NewNode(m.Node, m.unschedulable)
	if err != nil {
		t.Fatal(err)
	}
	if again, _, err := m.patch(created, m.Spec, Options{}); err != nil || string(again) != `{"spec":{"unschedulable":true}}` {
		t.Errorf("a created node gets the patch %s (%v)", again, err)
	}
	u := undo(created)
	if !annotations.IsOwned(u) || applied.Has(u) || len(u.Labels)+len(u.Finalizers) != 0 {
		t.Errorf("undone created node = %+v", u.ObjectMeta)
	}
}

// TestPatchBodyKeepsRestrictedLabels checks that the patch does not remove
// labels that a run with other credentials set. A node cannot remove them, and
// an attempt would make the whole patch fail.
func TestPatchBodyKeepsRestrictedLabels(t *testing.T) {
	const role = "node-role.kubernetes.io/x"
	m := testDesired()
	m.Labels[role] = ""
	live, err := NewNode(m.Node, m.unschedulable)
	if err != nil {
		t.Fatal(err)
	}
	patch, _, err := testDesired().patch(live, m.Spec, Options{AsNode: true})
	if err != nil || string(patch) != "{}" {
		t.Errorf("as the node: patch = %s (%v), want none", patch, err)
	}
	patch, _, err = testDesired().patch(live, m.Spec, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := mergeNode(t, live, patch).Labels[role]; ok {
		t.Error("with other credentials, the label is not removed")
	}
}
