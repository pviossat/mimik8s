package nodepatch

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/pviossat/mimik8s/pkg/internal/annotations"
	"github.com/pviossat/mimik8s/pkg/internal/testutil"
)

// patchStatus applies the patch for want, as the API server does.
func patchStatus(t *testing.T, live *corev1.Node, want corev1.NodeStatus) *corev1.Node {
	t.Helper()
	patch, err := StatusBody(live, want)
	if err != nil {
		t.Fatal(err)
	}
	return mergeNode(t, live, patch)
}

func resources(kv ...string) corev1.ResourceList {
	out := corev1.ResourceList{}
	for i := 0; i < len(kv); i += 2 {
		out[corev1.ResourceName(kv[i])] = resource.MustParse(kv[i+1])
	}
	return out
}

func addresses(ips ...string) []corev1.NodeAddress {
	var out []corev1.NodeAddress
	for _, ip := range ips {
		out = append(out, corev1.NodeAddress{Type: corev1.NodeInternalIP, Address: ip})
	}
	return out
}

// fullStatus is a status as the reconciler builds it.
func fullStatus() corev1.NodeStatus {
	return corev1.NodeStatus{
		Capacity:        resources("cpu", "4", "example.com/gpu", "1"),
		Addresses:       addresses("10.0.0.1", "fd00::1"),
		Images:          []corev1.ContainerImage{{Names: []string{"a"}}},
		NodeInfo:        corev1.NodeSystemInfo{KubeletVersion: "mimik8s-dev"},
		DaemonEndpoints: corev1.NodeDaemonEndpoints{KubeletEndpoint: corev1.DaemonEndpoint{Port: 1}},
		Conditions: append(Conditions(metav1.Unix(1, 0), nil, nil),
			corev1.NodeCondition{Type: "Custom", Status: corev1.ConditionTrue}),
	}
}

func adoptedNode() *corev1.Node {
	n := testutil.Node()
	n.Status = corev1.NodeStatus{
		Capacity:  resources("cpu", "2", "pods", "110"),
		Addresses: addresses("192.168.0.1"),
		NodeInfo:  corev1.NodeSystemInfo{KubeletVersion: "v1", OSImage: "linux"},
	}
	return n
}

func expectStatus(t *testing.T, got *corev1.Node, want corev1.NodeStatus) {
	t.Helper()
	if !equality.Semantic.DeepEqual(got.Status, want) {
		t.Errorf("status = %+v\nwant %+v", got.Status, want)
	}
}

func TestStatusApply(t *testing.T) {
	got := patchStatus(t, adoptedNode(), fullStatus())
	want := fullStatus()
	// Fields that the manifest does not set are kept.
	want.Capacity["pods"] = resource.MustParse("110")
	want.NodeInfo.OSImage = "linux"
	expectStatus(t, got, want)

	patch, err := StatusBody(got, fullStatus())
	if err != nil {
		t.Fatal(err)
	}
	if again := mergeNode(t, got, patch); !equality.Semantic.DeepEqual(got, again) {
		t.Errorf("a node in sync gets the patch %s", patch)
	}
}

func TestStatusRestoresAll(t *testing.T) {
	for name, node := range map[string]*corev1.Node{"adopted": adoptedNode(), "created": testutil.Node()} {
		t.Run(name, func(t *testing.T) {
			applied := patchStatus(t, node, fullStatus())
			// The recorded previous values do not change when the wanted values change.
			changed := fullStatus()
			changed.Capacity["cpu"] = resource.MustParse("8")
			changed.Addresses = addresses("10.0.0.2")
			got := patchStatus(t, patchStatus(t, applied, changed), corev1.NodeStatus{})

			want := *node.Status.DeepCopy()
			want.Conditions = fullStatus().Conditions[:len(defaultConditions)]
			expectStatus(t, got, want)
			if v, ok := got.Annotations[annotations.Applied]; ok {
				t.Errorf("the record is still there: %s", v)
			}
		})
	}
}

// TestStatusRestoresRemovedFields checks a field that is removed from the
// manifest, possibly while mimik8s is stopped. In that case, only the record on
// the node shows what the previous manifest set.
func TestStatusRestoresRemovedFields(t *testing.T) {
	applied := patchStatus(t, adoptedNode(), fullStatus())
	less := fullStatus()
	delete(less.Capacity, "example.com/gpu")
	delete(less.Capacity, "cpu")
	less.Capacity["memory"] = resource.MustParse("1Gi")
	less.Addresses, less.Images = nil, nil
	less.Conditions = less.Conditions[:len(defaultConditions)]
	got := patchStatus(t, applied, less)

	want := *less.DeepCopy()
	want.Capacity = resources("cpu", "2", "pods", "110", "memory", "1Gi")
	want.Addresses = addresses("192.168.0.1")
	want.NodeInfo.OSImage = "linux"
	expectStatus(t, got, want)

	// mimik8s no longer manages a removed field: another actor can set it.
	got.Status.Addresses = addresses("172.16.0.1")
	expectStatus(t, patchStatus(t, got, less), got.Status)
}

func TestStatusBrokenRecord(t *testing.T) {
	node := testutil.Node()
	node.Annotations = map[string]string{annotations.Applied: "{"}
	got := patchStatus(t, node, corev1.NodeStatus{})
	if _, ok := got.Annotations[annotations.Applied]; ok {
		t.Error("the broken record is still there")
	}
}

// TestStatusConditionsClearOmittedFields checks that a condition does not keep
// the reason and the message of the condition that it replaces.
func TestStatusConditionsClearOmittedFields(t *testing.T) {
	past := metav1.Unix(1, 0)
	status := func(overrides ...corev1.NodeCondition) corev1.NodeStatus {
		return corev1.NodeStatus{Conditions: Conditions(past, overrides, nil)}
	}
	find := func(n *corev1.Node, typ corev1.NodeConditionType) corev1.NodeCondition {
		t.Helper()
		i := conditionIndex(n.Status.Conditions, typ)
		if i < 0 {
			t.Fatalf("no condition %s", typ)
		}
		return n.Status.Conditions[i]
	}
	orig := testutil.Node()
	orig.Status.Conditions = []corev1.NodeCondition{{Type: "Custom", Status: corev1.ConditionFalse}}

	live := patchStatus(t, orig, status())
	live = patchStatus(t, live, status(
		corev1.NodeCondition{Type: corev1.NodeReady, Status: corev1.ConditionFalse},
		corev1.NodeCondition{Type: "Custom", Status: corev1.ConditionTrue, Reason: "R", Message: "m"}))
	if c := find(live, corev1.NodeReady); c.Status != corev1.ConditionFalse || c.Reason+c.Message != "" {
		t.Errorf("Ready keeps the former reason: %+v", c)
	}
	if c := find(live, "Custom"); c.Reason != "R" {
		t.Errorf("Custom = %+v", c)
	}
	live = patchStatus(t, live, corev1.NodeStatus{})
	if c := find(live, "Custom"); !equality.Semantic.DeepEqual(c, orig.Status.Conditions[0]) {
		t.Errorf("restored = %+v, want %+v", c, orig.Status.Conditions[0])
	}
}
