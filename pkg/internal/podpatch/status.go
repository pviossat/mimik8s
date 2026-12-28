// Package podpatch builds the requests that mimik8s sends to pods/status. It
// builds the reported status, and it applies and undoes the changes of the
// PodPatches and of the MirrorPods that do not require a new pod.
package podpatch

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/pviossat/mimik8s/pkg/internal/jsonutil"
)

// Overlay is a pod status block as written in a manifest. Unlike a
// corev1.PodStatus, it distinguishes an omitted field from a zero value.
type Overlay map[string]any

const allContainers = "*"

// WithoutNulls removes the null fields in place, so that a null is equivalent
// to an omitted field.
func (o Overlay) WithoutNulls() Overlay {
	jsonutil.DropNulls(map[string]any(o))
	return o
}

// clearedFields are the fields that the Running status does not set. On an
// owned pod, the fields of this list that the MirrorPod does not set must be
// cleared.
var clearedFields = []string{
	"message", "reason", "nominatedNodeName", "hostIP", "hostIPs", "podIP", "podIPs", "resize",
	"initContainerStatuses", "ephemeralContainerStatuses",
}

// ipPairs lists each single-IP field with its list field. The first entry of
// the list must be equal to the single IP.
var ipPairs = [][2]string{{"podIP", "podIPs"}, {"hostIP", "hostIPs"}}

var defaultConditions = []corev1.PodConditionType{
	corev1.PodInitialized, corev1.ContainersReady, corev1.PodReady, corev1.PodScheduled,
}

// OverlayFromStatus converts a status that does not come from a manifest file.
func OverlayFromStatus(st corev1.PodStatus) (Overlay, error) {
	raw, err := jsonutil.MarshalNoNulls(st)
	if err != nil {
		return nil, err
	}
	var out Overlay
	err = json.Unmarshal(raw, &out)
	return out, err
}

// Build merges the overlays, in order, over the Running status of a pod.
// unknown lists the containers that are in an overlay but not in the pod.
func Build(pod *corev1.Pod, now metav1.Time, overlays ...Overlay) (st corev1.PodStatus, unknown []string, err error) {
	base := RunningAt(pod, now)
	overlays = slices.DeleteFunc(slices.Clone(overlays), func(o Overlay) bool { return len(o) == 0 })
	if len(overlays) == 0 {
		return base, nil, nil
	}
	merged, err := OverlayFromStatus(base)
	if err != nil {
		return base, nil, err
	}

	readySet := map[string]bool{}
	for _, o := range overlays {
		for _, c := range jsonutil.Objects(o["conditions"]) {
			t, _ := c["type"].(string)
			readySet[t] = true
		}
		unknown = append(unknown, merged.merge(o, pod, now)...)
	}

	// If a container is not ready, the pod is not ready.
	if slices.ContainsFunc(jsonutil.Objects(merged["containerStatuses"]), func(c map[string]any) bool { return c["ready"] != true }) {
		for _, c := range jsonutil.Objects(merged["conditions"]) {
			t, _ := c["type"].(string)
			if (t == string(corev1.PodReady) || t == string(corev1.ContainersReady)) && !readySet[t] {
				c["status"], c["reason"] = string(corev1.ConditionFalse), "ContainersNotReady"
			}
		}
	}

	raw, err := json.Marshal(merged)
	if err != nil {
		return base, nil, err
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return base, nil, fmt.Errorf("decode the merged status: %w", err)
	}
	return st, unknown, nil
}

// merge applies an overlay in place: container statuses merge by name,
// conditions by type, and any other field is replaced.
func (o Overlay) merge(over Overlay, pod *corev1.Pod, now metav1.Time) (unknown []string) {
	for field, v := range over {
		switch field {
		case "containerStatuses", "initContainerStatuses", "ephemeralContainerStatuses":
			list, missing := mergeContainers(jsonutil.Objects(o[field]), jsonutil.Objects(v), containersOf(pod, field))
			o[field] = list
			unknown = append(unknown, missing...)
		case "conditions":
			o[field] = mergePodConditions(jsonutil.Objects(o[field]), jsonutil.Objects(v), now)
		default:
			o[field] = v
		}
	}
	for _, pair := range ipPairs {
		one, list := over[pair[0]], jsonutil.Objects(over[pair[1]])
		switch {
		case one != nil && len(list) == 0:
			o[pair[1]] = []any{map[string]any{"ip": one}}
		case one == nil && len(list) > 0:
			o[pair[0]] = list[0]["ip"]
		}
	}
	return unknown
}

// containersOf returns the name and the image of the containers that a status
// field covers.
func containersOf(pod *corev1.Pod, field string) []map[string]any {
	var out []map[string]any
	add := func(name, image string) { out = append(out, map[string]any{"name": name, "image": image}) }
	switch field {
	case "containerStatuses":
		for _, c := range pod.Spec.Containers {
			add(c.Name, c.Image)
		}
	case "initContainerStatuses":
		for _, c := range pod.Spec.InitContainers {
			add(c.Name, c.Image)
		}
	case "ephemeralContainerStatuses":
		for _, c := range pod.Spec.EphemeralContainers {
			add(c.Name, c.Image)
		}
	}
	return out
}

func mergeContainers(base, over, containers []map[string]any) (out []any, unknown []string) {
	named := func(list []map[string]any, name any) int {
		return slices.IndexFunc(list, func(c map[string]any) bool { return c["name"] == name })
	}
	for _, o := range over {
		if o["name"] != allContainers && named(containers, o["name"]) < 0 {
			unknown = append(unknown, fmt.Sprint(o["name"]))
		}
	}
	for _, c := range containers {
		i := named(base, c["name"])
		status, found := c, i >= 0
		if found {
			status = maps.Clone(base[i])
		}
		// The entry for a specific container overrides the entry for all containers.
		// The state is replaced as a whole, because a container has only one state.
		for _, name := range []any{allContainers, c["name"]} {
			if j := named(over, name); j >= 0 {
				maps.Copy(status, over[j])
				status["name"] = c["name"]
				found = true
			}
		}
		if found {
			out = append(out, status)
		}
	}
	return out, unknown
}

func mergePodConditions(base, over []map[string]any, now metav1.Time) []any {
	var out []any
	for _, b := range base {
		out = append(out, maps.Clone(b))
	}
	for _, o := range over {
		o = maps.Clone(o)
		i := slices.IndexFunc(out, func(c any) bool { return c.(map[string]any)["type"] == o["type"] })
		if i < 0 {
			if o["lastTransitionTime"] == nil {
				o["lastTransitionTime"] = now
			}
			out = append(out, o)
		} else {
			maps.Copy(out[i].(map[string]any), o)
		}
	}
	return out
}

// RunningAt returns the status of a pod whose containers all run since now.
func RunningAt(pod *corev1.Pod, now metav1.Time) corev1.PodStatus {
	conditions := make([]corev1.PodCondition, 0, len(defaultConditions))
	for _, t := range defaultConditions {
		conditions = append(conditions, corev1.PodCondition{Type: t, Status: corev1.ConditionTrue, LastTransitionTime: now})
	}
	statuses := make([]corev1.ContainerStatus, 0, len(pod.Spec.Containers))
	for _, c := range pod.Spec.Containers {
		statuses = append(statuses, corev1.ContainerStatus{
			Name:    c.Name,
			Image:   c.Image,
			Ready:   true,
			Started: new(true),
			State: corev1.ContainerState{
				Running: &corev1.ContainerStateRunning{StartedAt: now},
			},
		})
	}
	return corev1.PodStatus{
		Phase:             corev1.PodRunning,
		StartTime:         &now,
		Conditions:        conditions,
		ContainerStatuses: statuses,
	}
}

// IsRunning reports whether the pod already has the status of RunningAt,
// regardless of the timestamps.
func IsRunning(pod *corev1.Pod) bool {
	if pod.Status.Phase != corev1.PodRunning || pod.Status.StartTime == nil {
		return false
	}
	for _, t := range defaultConditions {
		if !slices.ContainsFunc(pod.Status.Conditions, func(c corev1.PodCondition) bool {
			return c.Type == t && c.Status == corev1.ConditionTrue
		}) {
			return false
		}
	}
	for _, c := range pod.Spec.Containers {
		if !slices.ContainsFunc(pod.Status.ContainerStatuses, func(s corev1.ContainerStatus) bool {
			return s.Name == c.Name && s.Image == c.Image && s.Ready && s.State.Running != nil
		}) {
			return false
		}
	}
	return true
}
