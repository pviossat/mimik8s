package nodepatch

import (
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestConditions(t *testing.T) {
	past, beat := metav1.Unix(1, 0), metav1.Unix(1000, 0)
	live := []corev1.NodeCondition{
		{Type: corev1.NodeMemoryPressure, Status: corev1.ConditionFalse, LastTransitionTime: past},
		{Type: corev1.NodeDiskPressure, Status: corev1.ConditionTrue, LastTransitionTime: past},
		{Type: "Custom", Status: corev1.ConditionTrue, LastTransitionTime: past},
	}
	got := Conditions(beat, []corev1.NodeCondition{
		{Type: corev1.NodeReady, Status: corev1.ConditionFalse, Reason: "Down", LastHeartbeatTime: past, LastTransitionTime: past},
		{Type: "Custom", Status: corev1.ConditionTrue},
	}, live)
	if len(got) != len(defaultConditions)+1 {
		t.Fatalf("got %d conditions, want %d", len(got), len(defaultConditions)+1)
	}
	for _, c := range got {
		if c.LastHeartbeatTime != beat {
			t.Errorf("%s heartbeat is not refreshed", c.Type)
		}
		switch c.Type {
		case corev1.NodeReady:
			if c.Status != corev1.ConditionFalse || c.Reason != "Down" || c.LastTransitionTime != past {
				t.Errorf("Ready = %+v, want the override", c)
			}
		case corev1.NodeMemoryPressure, "Custom":
			if c.LastTransitionTime != past {
				t.Errorf("%s transition time moved without a transition", c.Type)
			}
		case corev1.NodeDiskPressure:
			if c.LastTransitionTime == past {
				t.Errorf("%s transition time did not move", c.Type)
			}
		}
	}
	if defaultConditions[3].Status != corev1.ConditionTrue {
		t.Error("the defaults were modified")
	}
}
