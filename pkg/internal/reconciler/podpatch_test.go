package reconciler

import (
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/pviossat/mimik8s/pkg/internal/annotations"
	"github.com/pviossat/mimik8s/pkg/internal/manifests"
	"github.com/pviossat/mimik8s/pkg/internal/podpatch"
	"github.com/pviossat/mimik8s/pkg/internal/testutil"
)

func mustPatch(t *testing.T, body string) *manifests.PodPatch {
	t.Helper()
	p, err := manifests.DecodePodPatch(testutil.PodPatchYAML("p", body))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

const fullPatch = `    metadata:
      annotations: {added: "1", overwritten: new}
      finalizers: [ours, theirs]
    status:
      message: m
      podIP: 10.0.0.9
      conditions: [{type: custom, status: "True"}]
`

func patchedPod() *corev1.Pod {
	p := scheduledPod("s")
	p.Annotations = map[string]string{"overwritten": "old", "ext": "keep"}
	p.Finalizers = []string{"theirs"}
	p.Status = podpatch.RunningAt(p, metav1.Now().Rfc3339Copy())
	return p
}

func TestPodPatchApplyAndUndo(t *testing.T) {
	orig := patchedPod()
	p := mustPatch(t, fullPatch)

	got, _ := syncOnce(t, "s", nil, orig, p)
	if got.Annotations["added"] != "1" || got.Annotations["overwritten"] != "new" || got.Annotations["ext"] != "keep" {
		t.Errorf("annotations = %v", got.Annotations)
	}
	slices.Sort(got.Finalizers)
	if !slices.Equal(got.Finalizers, []string{"ours", "theirs"}) {
		t.Errorf("finalizers = %v", got.Finalizers)
	}
	if got.Status.Message != "m" || got.Status.PodIP != "10.0.0.9" || len(got.Status.Conditions) != 5 {
		t.Errorf("status = %+v", got.Status)
	}

	if _, acts := syncOnce(t, "s", nil, got, p); acts != nil {
		t.Errorf("a pod in sync got %v", acts)
	}

	undone, _ := syncOnce(t, "s", nil, got)
	if podpatch.IsPatched(undone) || !annotations.IsAdopted(undone) || undone.Annotations["added"] != "" ||
		undone.Annotations["overwritten"] != "old" || undone.Annotations["ext"] != "keep" || !slices.Equal(undone.Finalizers, orig.Finalizers) {
		t.Errorf("metadata = %v %v, want the original", undone.Annotations, undone.Finalizers)
	}
	if undone.Status.Message != "" || undone.Status.PodIP != "" || len(undone.Status.PodIPs) != 0 || len(undone.Status.Conditions) != 4 {
		t.Errorf("status = %+v, want the original", undone.Status)
	}
}

func TestPodPatchAddsNoFinalizerToDeletedPod(t *testing.T) {
	live := patchedPod()
	live.DeletionTimestamp, live.DeletionGracePeriodSeconds = &metav1.Time{}, new(int64)
	got, _ := syncOnce(t, "s", nil, live, mustPatch(t, fullPatch))
	if !slices.Equal(got.Finalizers, []string{"theirs"}) {
		t.Errorf("finalizers = %v, want [theirs]", got.Finalizers)
	}
	if got.Annotations["added"] != "1" {
		t.Error("the other changes were not applied")
	}
}

// TestUndoTerminatedContainer checks that a terminated container that cannot
// restart does not block the rest of the undo, such as the finalizer release.
func TestUndoTerminatedContainer(t *testing.T) {
	p := mustPatch(t, fullPatch+"      containerStatuses: [{name: \"*\", ready: false, state: {terminated: {exitCode: 1}}}]\n")
	orig := patchedPod()
	orig.Spec.RestartPolicy = corev1.RestartPolicyNever
	live, _ := syncOnce(t, "s", nil, orig, p)
	got, _ := syncOnce(t, "s", nil, live)
	if podpatch.IsPatched(got) || !slices.Equal(got.Finalizers, []string{"theirs"}) || got.Status.Message != "" {
		t.Errorf("not undone: %v %v %q", got.Annotations, got.Finalizers, got.Status.Message)
	}
	if got.Status.ContainerStatuses[0].State.Terminated == nil {
		t.Error("the terminated state was not kept")
	}
	if _, acts := syncOnce(t, "s", nil, got); acts != nil {
		t.Errorf("the pod that cannot restart got %v at the next sync", acts)
	}

	live.Spec.RestartPolicy = corev1.RestartPolicyAlways
	if got, _ := syncOnce(t, "s", nil, live); got.Status.ContainerStatuses[0].State.Running == nil {
		t.Error("a container that can restart is not running")
	}
}
