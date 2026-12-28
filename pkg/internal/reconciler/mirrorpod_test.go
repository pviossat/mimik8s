package reconciler

import (
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/pviossat/mimik8s/pkg/internal/annotations"
	"github.com/pviossat/mimik8s/pkg/internal/applied"
	"github.com/pviossat/mimik8s/pkg/internal/testutil"
)

func fullMirror() *corev1.Pod {
	p := testutil.Pod("a")
	p.Annotations = map[string]string{"x": "1"}
	p.Finalizers = []string{"f"}
	p.Status = corev1.PodStatus{PodIP: "10.0.0.9", Conditions: []corev1.PodCondition{{Type: "custom", Status: corev1.ConditionTrue}}}
	return p
}

func TestMirrorPodPatchedInPlace(t *testing.T) {
	live, _ := syncOnce(t, "a", fullMirror(), nil)
	if live.Annotations["x"] != "1" || !slices.Equal(live.Finalizers, []string{"f"}) || live.Status.PodIP != "10.0.0.9" {
		t.Fatalf("created pod = %+v", live)
	}
	if _, acts := syncOnce(t, "a", fullMirror(), live); acts != nil {
		t.Errorf("a pod in sync got %v", acts)
	}

	changed := fullMirror()
	changed.Annotations = map[string]string{"y": "2"}
	changed.Finalizers = []string{"g"}
	changed.Status = corev1.PodStatus{Message: "m"}
	// The manifest fully defines an owned pod: changes by other actors are
	// reverted.
	live.Annotations["ext"] = "x"
	live.Finalizers = append(live.Finalizers, "ext")
	if applied.Has(live) || !annotations.IsOwned(live) {
		t.Errorf("annotations = %v, want the tag and no record", live.Annotations)
	}
	got, acts := syncOnce(t, "a", changed, live)
	if !slices.Equal(acts, []string{"patch/status"}) {
		t.Fatalf("actions = %v, want one patch", acts)
	}
	_, hasX := got.Annotations["x"]
	_, hasExt := got.Annotations["ext"]
	if hasX || hasExt || applied.Has(got) || got.Annotations["y"] != "2" || !slices.Equal(got.Finalizers, []string{"g"}) {
		t.Errorf("metadata = %v %v", got.Annotations, got.Finalizers)
	}
	if got.Status.Message != "m" || got.Status.PodIP != "" || len(got.Status.PodIPs) != 0 || len(got.Status.Conditions) != 4 {
		t.Errorf("status = %+v", got.Status)
	}
	if _, acts := syncOnce(t, "a", changed, got); acts != nil {
		t.Errorf("a pod in sync got %v", acts)
	}
}

func TestPodPatchSkipsMirrorPod(t *testing.T) {
	p := mustPatch(t, fullPatch)
	live, _ := syncOnce(t, "a", testutil.Pod("a"), nil, p)
	if live.Status.Message != "" || live.Annotations["added"] != "" || live.Finalizers != nil {
		t.Errorf("patched: %v %v %q", live.Annotations, live.Finalizers, live.Status.Message)
	}
}

// TestRemovedFinalizerReleasesPod checks that removing a finalizer from the
// MirrorPod releases a deleted pod, such as a pod that must be recreated.
func TestRemovedFinalizerReleasesPod(t *testing.T) {
	live, _ := syncOnce(t, "a", fullMirror(), nil)
	live.DeletionTimestamp, live.DeletionGracePeriodSeconds = &metav1.Time{}, new(int64)

	if got, acts := syncOnce(t, "a", nil, live); acts != nil || len(got.Finalizers) != 1 {
		t.Errorf("without its MirrorPod, the pod got %v and has the finalizers %v", acts, got.Finalizers)
	}
	want := fullMirror()
	want.Finalizers = nil
	want.Spec.Containers[0].Image = "pause:2"
	if got, _ := syncOnce(t, "a", want, live); len(got.Finalizers) != 0 {
		t.Errorf("finalizers = %v, want none", got.Finalizers)
	}
}
