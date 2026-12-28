package podpatch

import (
	"encoding/json"
	"slices"

	corev1 "k8s.io/api/core/v1"
)

// Patch holds the changes that a PodPatch or a MirrorPod makes in place to a pod.
type Patch struct {
	Name        string // name of the PodPatch, or empty for a MirrorPod
	Annotations map[string]string
	Finalizers  []string
	Status      Overlay
}

func Overlays(patches []*Patch) []Overlay {
	out := make([]Overlay, len(patches))
	for i, p := range patches {
		out[i] = p.Status
	}
	return out
}

// replaceIPs makes a status patch replace the existing IPs of the pod. By
// default, the IP lists merge by key, so a changed IP would be added to the old
// one. The container statuses do not need this directive, because the API
// server replaces these lists as a whole.
func replaceIPs(patch, current map[string]any) {
	for _, field := range []string{"podIPs", "hostIPs"} {
		if list, ok := patch[field].([]any); ok && current[field] != nil {
			patch[field] = append(slices.Clone(list), map[string]any{"$patch": "replace"})
		}
	}
}

// KeepTerminated returns a copy of want. In this copy, a terminated container
// that the restart policy does not allow to restart keeps its live status.
// Otherwise, the API server would reject the whole request. stuck reports
// whether there is such a container.
func KeepTerminated(live *corev1.Pod, want corev1.PodStatus) (st corev1.PodStatus, stuck bool) {
	st = *want.DeepCopy()
	stuck = keepTerminated(st.ContainerStatuses, live.Status.ContainerStatuses, live.Spec.RestartPolicy)
	if stuck {
		for i, c := range st.Conditions {
			if c.Type == corev1.PodReady || c.Type == corev1.ContainersReady {
				st.Conditions[i].Status, st.Conditions[i].Reason = corev1.ConditionFalse, "ContainersNotReady"
			}
		}
	}
	return st, stuck
}

// keepTerminatedFields applies the rule of KeepTerminated to the status fields
// to restore.
func keepTerminatedFields(live *corev1.Pod, fields map[string]any) error {
	for field, l := range map[string]struct {
		statuses []corev1.ContainerStatus
		policy   corev1.RestartPolicy
	}{
		"containerStatuses": {live.Status.ContainerStatuses, live.Spec.RestartPolicy},
		// An init container does not run again after the pod is initialized.
		"initContainerStatuses": {live.Status.InitContainerStatuses, corev1.RestartPolicyNever},
	} {
		if fields[field] == nil {
			continue
		}
		raw, err := json.Marshal(fields[field])
		if err != nil {
			return err
		}
		var want []corev1.ContainerStatus
		if err := json.Unmarshal(raw, &want); err != nil {
			return err
		}
		if !keepTerminated(want, l.statuses, l.policy) {
			continue
		}
		if raw, err = json.Marshal(want); err != nil {
			return err
		}
		var list []any
		if err := json.Unmarshal(raw, &list); err != nil {
			return err
		}
		fields[field] = list
	}
	return nil
}

func keepTerminated(want, live []corev1.ContainerStatus, policy corev1.RestartPolicy) (stuck bool) {
	for i, w := range want {
		for _, l := range live {
			if l.Name == w.Name && l.State.Terminated != nil && w.State.Terminated == nil &&
				!canRestart(policy, l.State.Terminated.ExitCode) {
				want[i] = *l.DeepCopy()
				stuck = true
			}
		}
	}
	return stuck
}

func canRestart(policy corev1.RestartPolicy, exitCode int32) bool {
	switch policy {
	case corev1.RestartPolicyNever:
		return false
	case corev1.RestartPolicyOnFailure:
		return exitCode != 0
	}
	return true
}
