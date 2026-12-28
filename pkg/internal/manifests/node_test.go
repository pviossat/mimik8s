package manifests

import (
	"slices"
	"testing"
)

func TestDropRestrictedLabels(t *testing.T) {
	m := testManifests()
	m.Node.Labels["node-role.kubernetes.io/worker"] = ""
	m.DropRestrictedLabels()
	if len(m.Node.Labels) != 1 || m.Node.Labels["k"] != "v" {
		t.Errorf("labels = %v, want only k", m.Node.Labels)
	}
	if !slices.Equal(m.DroppedLabels, []string{"node-role.kubernetes.io/worker"}) {
		t.Errorf("dropped = %v", m.DroppedLabels)
	}
}
