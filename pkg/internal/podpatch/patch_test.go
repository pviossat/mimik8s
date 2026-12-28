package podpatch

import (
	"encoding/json"
	"testing"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
)

// patched applies the patch from the live status to want, as the API server does.
func patched(t *testing.T, live, want corev1.PodStatus) corev1.PodStatus {
	t.Helper()
	pod := corev1.Pod{Status: live}
	patch, err := PatchBody(&pod, nil, want)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(pod)
	if err != nil {
		t.Fatal(err)
	}
	merged, err := strategicpatch.StrategicMergePatch(raw, patch, corev1.Pod{})
	if err != nil {
		t.Fatal(err)
	}
	var out corev1.Pod
	if err := json.Unmarshal(merged, &out); err != nil {
		t.Fatal(err)
	}
	return out.Status
}

func TestPodStatusPatchReplacesPodIPs(t *testing.T) {
	got := patched(t, corev1.PodStatus{PodIPs: []corev1.PodIP{{IP: "10.0.0.42"}}}, corev1.PodStatus{PodIPs: []corev1.PodIP{{IP: "10.0.0.43"}}})
	if ips := got.PodIPs; len(ips) != 1 || ips[0].IP != "10.0.0.43" {
		t.Errorf("podIPs = %v, want the new one only", ips)
	}
}

func TestPodStatusPatchReplacesContainerState(t *testing.T) {
	want := corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
		Name:  "main",
		State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}},
	}}}
	terminated := corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 1}}
	for name, live := range map[string]corev1.PodStatus{
		"terminated": {ContainerStatuses: []corev1.ContainerStatus{{Name: "main", ContainerID: "x", State: terminated}}},
		"no status":  {},
	} {
		t.Run(name, func(t *testing.T) {
			got := patched(t, live, want).ContainerStatuses
			if len(got) != 1 || got[0].ContainerID != "" {
				t.Fatalf("statuses = %+v", got)
			}
			if st := got[0].State; st.Running == nil || st.Terminated != nil || st.Waiting != nil {
				t.Errorf("state = %+v, want running only", st)
			}
		})
	}
}
