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

func loadNodeSpec(t *testing.T, spec string) *Manifests {
	t.Helper()
	m, err := Load(writeManifests(t, map[string]string{"node.yaml": nodeYAML + "spec: {template: {spec: " + spec + "}}\n"}))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestLoadUnschedulable(t *testing.T) {
	for spec, want := range map[string]*bool{
		"{}":                     nil,
		"{unschedulable: null}":  nil,
		"{unschedulable: false}": new(false),
		"{unschedulable: true}":  new(true),
	} {
		m := loadNodeSpec(t, spec)
		if got := m.Unschedulable; (got == nil) != (want == nil) || got != nil && *got != *want {
			t.Errorf("%s: unschedulable = %v, want %v", spec, got, want)
		}
	}
}

func TestLoadPodCIDR(t *testing.T) {
	for spec, want := range map[string][]string{
		"{podCIDR: 10.1.0.0/24}":                          {"10.1.0.0/24"},
		"{podCIDRs: [10.1.0.0/24, \"fd00::/64\"]}":        {"10.1.0.0/24", "fd00::/64"},
		"{podCIDR: 10.1.0.0/24, podCIDRs: [10.2.0.0/24]}": {"10.1.0.0/24"},
	} {
		got := loadNodeSpec(t, spec).Node.Spec
		if !slices.Equal(got.PodCIDRs, want) || got.PodCIDR != want[0] {
			t.Errorf("%s: podCIDR = %s, podCIDRs = %v, want %v", spec, got.PodCIDR, got.PodCIDRs, want)
		}
	}
}
