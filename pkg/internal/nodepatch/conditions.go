package nodepatch

import (
	"slices"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var defaultConditions = []corev1.NodeCondition{
	{
		Type:    corev1.NodeMemoryPressure,
		Status:  corev1.ConditionFalse,
		Reason:  "KubeletHasSufficientMemory",
		Message: "kubelet has sufficient memory available",
	},
	{
		Type:    corev1.NodeDiskPressure,
		Status:  corev1.ConditionFalse,
		Reason:  "KubeletHasNoDiskPressure",
		Message: "kubelet has no disk pressure",
	},
	{
		Type:    corev1.NodePIDPressure,
		Status:  corev1.ConditionFalse,
		Reason:  "KubeletHasSufficientPID",
		Message: "kubelet has sufficient PID available",
	},
	{
		Type:    corev1.NodeReady,
		Status:  corev1.ConditionTrue,
		Reason:  "KubeletReady",
		Message: "kubelet is posting ready status",
	},
}

func conditionIndex(list []corev1.NodeCondition, t corev1.NodeConditionType) int {
	return slices.IndexFunc(list, func(c corev1.NodeCondition) bool { return c.Type == t })
}

// Conditions overrides the default conditions with the conditions of the
// manifest, by type. The heartbeat time is always beat, so that the node stays
// alive. The transition time changes only when the status changes, unless the
// manifest sets it.
func Conditions(beat metav1.Time, overrides, live []corev1.NodeCondition) []corev1.NodeCondition {
	out := slices.Clone(defaultConditions)
	for _, c := range overrides {
		if i := conditionIndex(out, c.Type); i >= 0 {
			out[i] = c
		} else {
			out = append(out, c)
		}
	}
	for i := range out {
		c := &out[i]
		c.LastHeartbeatTime = beat
		if !c.LastTransitionTime.IsZero() {
			continue
		}
		if j := conditionIndex(live, c.Type); j >= 0 && live[j].Status == c.Status && !live[j].LastTransitionTime.IsZero() {
			c.LastTransitionTime = live[j].LastTransitionTime
		} else {
			c.LastTransitionTime = metav1.Now().Rfc3339Copy()
		}
	}
	return out
}

func IsReady(node *corev1.Node) bool {
	i := conditionIndex(node.Status.Conditions, corev1.NodeReady)
	return i >= 0 && node.Status.Conditions[i].Status == corev1.ConditionTrue
}
