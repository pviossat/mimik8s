package podpatch

import (
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"

	"github.com/pviossat/mimik8s/pkg/internal/testutil"
)

func mustOverlay(t *testing.T, body string) Overlay {
	t.Helper()
	var raw struct {
		Status Overlay `json:"status"`
	}
	if err := yaml.UnmarshalStrict([]byte(body), &raw); err != nil {
		t.Fatal(err)
	}
	return raw.Status
}

func TestBuildStatus(t *testing.T) {
	pod := testutil.Pod("a")
	pod.Spec.Containers = append(pod.Spec.Containers, corev1.Container{Name: "aux", Image: "aux:1"})
	first := mustOverlay(t, `    status:
      podIP: 10.0.0.1
      containerStatuses:
        - {name: "*", restartCount: 3, state: {waiting: {reason: Crash}}, ready: false}
        - {name: aux, restartCount: 4}
        - {name: nope, restartCount: 9}
`)
	second := mustOverlay(t, "    status: {podIPs: [{ip: 10.0.0.2}], containerStatuses: [{name: main, restartCount: 7}]}\n")
	st, unknown, err := Build(pod, metav1.Now(), first, second)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(unknown, []string{"nope"}) {
		t.Errorf("unknown = %v", unknown)
	}
	if st.PodIP != "10.0.0.2" || len(st.PodIPs) != 1 || st.PodIPs[0].IP != "10.0.0.2" {
		t.Errorf("podIP = %s %v, want the last patch", st.PodIP, st.PodIPs)
	}
	for i, want := range []corev1.ContainerStatus{{Name: "main", Image: "pause:1", RestartCount: 7}, {Name: "aux", Image: "aux:1", RestartCount: 4}} {
		c := st.ContainerStatuses[i]
		if c.Name != want.Name || c.Image != want.Image || c.RestartCount != want.RestartCount || c.Ready ||
			c.State.Waiting == nil || c.State.Running != nil {
			t.Errorf("container %d = %+v", i, c)
		}
	}
	for _, c := range st.Conditions {
		want := corev1.ConditionTrue
		if c.Type == corev1.PodReady || c.Type == corev1.ContainersReady {
			want = corev1.ConditionFalse
		}
		if c.Status != want {
			t.Errorf("%s = %s, want %s", c.Type, c.Status, want)
		}
	}

	explicit := mustOverlay(t, "    status: {conditions: [{type: Ready, status: \"True\"}]}\n")
	st, _, _ = Build(pod, metav1.Now(), first, explicit)
	for _, c := range st.Conditions {
		if c.Type == corev1.PodReady && c.Status != corev1.ConditionTrue {
			t.Error("an explicit Ready condition was overridden")
		}
	}
}
