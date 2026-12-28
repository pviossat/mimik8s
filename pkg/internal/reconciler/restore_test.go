package reconciler

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/pviossat/mimik8s/pkg/internal/annotations"
	"github.com/pviossat/mimik8s/pkg/internal/applied"
	"github.com/pviossat/mimik8s/pkg/internal/nodepatch"
	"github.com/pviossat/mimik8s/pkg/internal/podpatch"
	"github.com/pviossat/mimik8s/pkg/internal/testutil"
)

// richPod is a pod whose status has its own value in every field that the tests
// patch.
func richPod() *corev1.Pod {
	p := patchedPod()
	past := metav1.Unix(1600000000, 0)
	waiting := corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "Pulling"}}
	p.Status = corev1.PodStatus{
		Phase:   corev1.PodPending,
		Message: "before",
		PodIP:   "10.1.1.1",
		PodIPs:  []corev1.PodIP{{IP: "10.1.1.1"}},
		Conditions: []corev1.PodCondition{
			{Type: corev1.PodScheduled, Status: corev1.ConditionTrue, LastTransitionTime: past},
			{Type: corev1.PodReady, Status: corev1.ConditionFalse, Reason: "Pulling", Message: "wait", LastTransitionTime: past},
			{Type: "custom", Status: corev1.ConditionFalse, Reason: "Before", LastTransitionTime: past},
		},
		ContainerStatuses: []corev1.ContainerStatus{{Name: "c", Image: "nginx", ContainerID: "id", RestartCount: 2, State: waiting}},
	}
	return p
}

func restorePod(t *testing.T, live *corev1.Pod) *corev1.Pod {
	t.Helper()
	r, cs := testReconciler(t, nil, live.DeepCopy())
	if err := r.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	return mustGetPod(t, cs, live.Name)
}

func checkRestored(t *testing.T, live, orig *corev1.Pod) {
	t.Helper()
	got := restorePod(t, live)
	// Conditions merge by type, which does not preserve their order.
	want := map[corev1.PodConditionType]corev1.PodCondition{}
	for _, c := range orig.Status.Conditions {
		want[c.Type] = c
	}
	for _, c := range got.Status.Conditions {
		if !equality.Semantic.DeepEqual(c, want[c.Type]) {
			t.Errorf("condition = %+v, want %+v", c, want[c.Type])
		}
	}
	if len(got.Status.Conditions) != len(want) {
		t.Errorf("%d conditions, want %d", len(got.Status.Conditions), len(want))
	}
	got, orig = got.DeepCopy(), orig.DeepCopy()
	got.Status.Conditions, orig.Status.Conditions = nil, nil
	if !equality.Semantic.DeepEqual(got.ObjectMeta, orig.ObjectMeta) || !equality.Semantic.DeepEqual(got.Status, orig.Status) {
		t.Errorf("restored = %+v\n%+v, want\n%+v\n%+v", got.ObjectMeta, got.Status, orig.ObjectMeta, orig.Status)
	}
}

// TestRestoreAcrossRuns follows a pod through several runs that crash. Each
// sync uses a new reconciler, so only the annotations preserve the previous
// values.
func TestRestoreAcrossRuns(t *testing.T) {
	orig := richPod()
	live, _ := syncOnce(t, "s", nil, orig, mustPatch(t, fullPatch))
	checkRestored(t, live, orig)

	// The patch has different values in the next run.
	changed := mustPatch(t, `    metadata:
      annotations: {overwritten: newer}
    status:
      podIP: 10.0.0.10
      containerStatuses: [{name: c, ready: false, state: {waiting: {reason: Crash}}}]
`)
	live, _ = syncOnce(t, "s", nil, live, changed)
	if _, added := live.Annotations["added"]; added || live.Annotations["overwritten"] != "newer" {
		t.Errorf("annotations = %v", live.Annotations)
	}
	st := live.Status
	if st.Phase != corev1.PodRunning || st.PodIP != "10.0.0.10" || st.Message != "before" || len(st.PodIPs) != 1 {
		t.Errorf("status = %+v", st)
	}
	if _, acts := syncOnce(t, "s", nil, live, changed); acts != nil {
		t.Errorf("a pod in sync got %v", acts)
	}
	checkRestored(t, live, orig)

	// The patch is removed: the pod gets its own values back, but is still Running.
	live, _ = syncOnce(t, "s", nil, live)
	st = live.Status
	if st.Phase != corev1.PodRunning || st.PodIP != "10.1.1.1" || !podpatch.IsRunning(live) || podpatch.IsPatched(live) {
		t.Errorf("status = %+v", st)
	}
	for _, c := range st.Conditions {
		if c.Type == corev1.PodReady && c.Reason+c.Message != "" {
			t.Errorf("the Ready condition keeps the former reason: %+v", c)
		}
	}
	if _, acts := syncOnce(t, "s", nil, live); acts != nil {
		t.Errorf("a pod in sync got %v", acts)
	}
	checkRestored(t, live, orig)
}

func TestRestoreScheduledPod(t *testing.T) {
	orig := scheduledPod("s")
	live, _ := syncOnce(t, "s", nil, orig)
	if !annotations.IsAdopted(live) || live.Status.Phase != corev1.PodRunning {
		t.Fatalf("pod = %+v", live)
	}
	checkRestored(t, live, orig)
}

func TestRestoreMirrorPodAdopted(t *testing.T) {
	orig := richPod()
	want := fullMirror()
	want.Name = "s"
	live, _ := syncOnce(t, "s", want, orig)
	if live.Status.PodIP != "10.0.0.9" || !annotations.IsAdopted(live) {
		t.Fatalf("pod = %+v", live)
	}
	checkRestored(t, live, orig)
}

// TestRestoreTerminatedContainer checks that a field that cannot be restored
// does not prevent the restoration of the other fields.
func TestRestoreTerminatedContainer(t *testing.T) {
	orig := richPod()
	orig.Spec.RestartPolicy = corev1.RestartPolicyNever
	live, _ := syncOnce(t, "s", nil, orig, mustPatch(t, fullPatch+"      containerStatuses: [{name: \"*\", ready: false, state: {terminated: {exitCode: 1}}}]\n"))
	got := restorePod(t, live)
	if got.Status.ContainerStatuses[0].State.Terminated == nil || got.Status.PodIP != "10.1.1.1" || len(got.Finalizers) != 1 {
		t.Errorf("pod = %+v", got)
	}
}

func TestLostRecord(t *testing.T) {
	synced, _ := syncOnce(t, "s", nil, richPod())
	for name, change := range map[string]func(map[string]string){
		"missing": func(a map[string]string) { delete(a, annotations.Applied) },
		"broken":  func(a map[string]string) { a[annotations.Applied] = "{" },
	} {
		t.Run(name, func(t *testing.T) {
			live := synced.DeepCopy()
			change(live.Annotations)
			if !podpatch.RecordLost(live) || podpatch.RecordLost(synced) {
				t.Error("the lost record is not reported")
			}
			if got := restorePod(t, live); applied.Has(got) || annotations.IsAdopted(got) || got.Status.Phase != corev1.PodRunning {
				t.Errorf("pod = %+v", got)
			}
			if got, _ := syncOnce(t, "s", nil, live); podpatch.RecordLost(got) {
				t.Error("the next sync does not write a new record")
			}
		})
	}
}

// TestRestoreNodeAfterFailedStart checks that the Managed annotation is removed
// even if the first run failed before it applied the status.
func TestRestoreNodeAfterFailedStart(t *testing.T) {
	ctx := context.Background()
	r, cs := testReconciler(t, nil)
	node := testutil.Node()
	node.Labels, node.Annotations = nil, nil
	if err := cs.Tracker().Add(node); err != nil {
		t.Fatal(err)
	}
	m := testManifests(t)
	m.Node.Labels, m.Node.Annotations = nil, nil
	live, err := r.applyNodeMeta(ctx, m, node)
	if err != nil {
		t.Fatal(err)
	}
	if !annotations.IsAdopted(live) || nodepatch.RecordLost(live) {
		t.Errorf("annotations = %v", live.Annotations)
	}
	if err := r.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if got := getNode(cs); got == nil || len(got.Annotations) != 0 {
		t.Errorf("node = %+v", got)
	}
}
