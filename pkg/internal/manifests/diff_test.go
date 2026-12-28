package manifests

import (
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/pviossat/mimik8s/pkg/apis/config/v1alpha1"
	"github.com/pviossat/mimik8s/pkg/internal/testutil"
)

func TestDiffManifests(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(m *Manifests)
		want   Diff
	}{
		{"no change", func(*Manifests) {}, Diff{}},
		{"node renamed", func(m *Manifests) { m.Node.Name = "other" }, Diff{NodeRenamed: true}},
		{"node label", func(m *Manifests) { m.Node.Labels["k"] = "w" }, Diff{NodeMeta: true}},
		{"node spec", func(m *Manifests) { m.Node.Spec.Unschedulable = true }, Diff{NodeMeta: true}},
		{"node unschedulable now managed", func(m *Manifests) { m.Unschedulable = new(bool) }, Diff{NodeMeta: true}},
		{"node status", func(m *Manifests) {
			m.Node.Status.Addresses = []corev1.NodeAddress{{Type: corev1.NodeInternalIP, Address: "10.0.0.1"}}
		}, Diff{NodeStatus: true}},
		{"node usage", func(m *Manifests) { m.NodeUsage.CPU = resource.NewQuantity(1, resource.DecimalSI) }, Diff{metrics: true}},
		{"pod metrics", func(m *Manifests) {
			m.PodMetrics["default/a"] = &v1alpha1.PodMetrics{}
		}, Diff{metrics: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old, cur := testManifests(), testManifests()
			for _, m := range []*Manifests{old, cur} {
				addPods(t, m, testutil.Pod("a"), testutil.Pod("b"))
			}
			tt.mutate(cur)
			checkDiff(t, Compare(old, cur), tt.want)
		})
	}
}

func TestDiffPods(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(pods []*corev1.Pod) []*corev1.Pod
		want   Diff
	}{
		{"pod added", func(pods []*corev1.Pod) []*corev1.Pod { return append(pods, testutil.Pod("c")) }, Diff{PodsAdded: []string{"default/c"}}},
		{"pod removed", func(pods []*corev1.Pod) []*corev1.Pod { return pods[:1] }, Diff{PodsRemoved: []string{"default/b"}}},
		{"pod spec", func(pods []*corev1.Pod) []*corev1.Pod {
			pods[0].Spec.Containers[0].Image = "pause:2"
			pods[0].Labels["app"] = "z"
			return pods
		}, Diff{PodsRecreate: []string{"default/a"}}},
		{"pod label", func(pods []*corev1.Pod) []*corev1.Pod {
			pods[1].Labels["app"] = "z"
			return pods
		}, Diff{PodsRecreate: []string{"default/b"}}},
		{"pod finalizer", func(pods []*corev1.Pod) []*corev1.Pod {
			pods[1].Finalizers = []string{"f"}
			return pods
		}, Diff{PodsPatch: []string{"default/b"}}},
		{"pod status", func(pods []*corev1.Pod) []*corev1.Pod {
			pods[0].Status.PodIP = "10.0.0.2"
			return pods
		}, Diff{PodsPatch: []string{"default/a"}}},
		{"pod annotation and status", func(pods []*corev1.Pod) []*corev1.Pod {
			pods[0].Annotations = map[string]string{"x": "y"}
			pods[0].Status.PodIP = "10.0.0.2"
			return pods
		}, Diff{PodsPatch: []string{"default/a"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old, cur := testManifests(), testManifests()
			addPods(t, old, testutil.Pod("a"), testutil.Pod("b"))
			addPods(t, cur, tt.mutate([]*corev1.Pod{testutil.Pod("a"), testutil.Pod("b")})...)
			checkDiff(t, Compare(old, cur), tt.want)
		})
	}
}

func checkDiff(t *testing.T, got, want Diff) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("diff = %+v, want %+v", got, want)
	}
	if got.Empty() != reflect.DeepEqual(want, Diff{}) {
		t.Errorf("empty() = %v", got.Empty())
	}
}

func TestReloadDetectsPodPatchChange(t *testing.T) {
	build := func(body string) *Manifests {
		m := testManifests()
		m.PodPatches = []*PodPatch{mustPatch(t, "p", body)}
		addPods(t, m, testutil.Pod("a"))
		return m
	}
	d := Compare(build("    status: {message: a}\n"), build("    status: {message: b}\n"))
	// The patch does not apply to the pod of a MirrorPod.
	if !d.PodPatches || d.PodsPatch != nil {
		t.Errorf("diff = %+v", d)
	}
	if d := Compare(build("    status: {message: a}\n"), build("    status: {message: a}\n")); !d.Empty() {
		t.Errorf("diff = %+v, want none", d)
	}
}

// TestDiffFollowsThePodHash checks a change that keeps the same value but
// changes the hash, and so recreates the pod.
func TestDiffFollowsThePodHash(t *testing.T) {
	build := func(memory string) *Manifests {
		m, err := Load(writeManifests(t, map[string]string{
			"node.yaml": nodeYAML,
			"pod.yaml":  podYAML + "          resources: {requests: {memory: " + memory + "}}\n",
		}))
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	old, cur := build("1024"), build("1Ki")
	recreated := old.Desired["default/p"].Hash != cur.Desired["default/p"].Hash
	if d := Compare(old, cur); recreated != (len(d.PodsRecreate) == 1) || recreated == d.Empty() {
		t.Errorf("the hash changed: %v, but the diff is %+v", recreated, d)
	}
}
