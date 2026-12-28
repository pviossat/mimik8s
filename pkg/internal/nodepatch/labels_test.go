package nodepatch

import "testing"

func TestRestrictedLabel(t *testing.T) {
	tests := map[string]bool{
		"node-type":                              false,
		"example.com/a":                          false,
		"notkubernetes.io/a":                     false,
		"kubernetes.io/hostname":                 false,
		"topology.kubernetes.io/zone":            false,
		"node.kubernetes.io/instance-type":       false,
		"kubelet.kubernetes.io/x":                false,
		"kubernetes.io/x":                        true,
		"node-role.kubernetes.io/worker":         true,
		"foo.k8s.io/x":                           true,
		"node-restriction.kubernetes.io/x":       true,
		"team.node-restriction.kubernetes.io/fo": true,
	}
	for key, want := range tests {
		if got := RestrictedLabel(key); got != want {
			t.Errorf("RestrictedLabel(%q) = %v, want %v", key, got, want)
		}
	}
}
