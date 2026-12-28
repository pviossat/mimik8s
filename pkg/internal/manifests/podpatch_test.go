package manifests

import (
	"strings"
	"testing"

	"github.com/pviossat/mimik8s/pkg/internal/testutil"
)

func TestDecodePodPatchErrors(t *testing.T) {
	patch := func(body string) string { return string(testutil.PodPatchYAML("p", body)) }
	tests := map[string]struct{ doc, wantErr string }{
		"no name":          {"spec: {selector: {}}", "metadata.name: is required"},
		"no selector":      {"metadata: {name: p}", "spec.selector: is required"},
		"invalid selector": {"metadata: {name: p}\nspec: {selector: {matchExpressions: [{key: a, operator: Nope}]}}", "spec.selector"},
		"labels":           {patch("    metadata: {labels: {a: b}}\n"), "unknown field"},
		"spec":             {patch("    spec: {}\n"), "unknown field"},
		"mirror":           {patch("    metadata: {annotations: {kubernetes.io/config.mirror: x}}\n"), "cannot be set"},
		"own annotation":   {patch("    metadata: {annotations: {mimik8s.sh/managed: x}}\n"), "cannot be set"},
		"qosClass":         {patch("    status: {qosClass: Burstable}\n"), "qosClass"},
		"resource claims":  {patch("    status: {resourceClaimStatuses: [{name: a}]}\n"), "resourceClaimStatuses"},
		"podIPs mismatch":  {patch("    status: {podIP: 10.0.0.1, podIPs: [{ip: 10.0.0.2}]}\n"), "podIPs[0]"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := DecodePodPatch([]byte(tt.doc)); err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestPodPatchMatches(t *testing.T) {
	p := mustPatch(t, "p", "    status: {}\n")
	p.namespaces = []string{"a"}
	pod := testutil.Pod("x")
	pod.Namespace = "a"
	other := testutil.Pod("x")
	other.Namespace = "b"
	if !p.matches(pod) || p.matches(other) {
		t.Error("namespaces are not respected")
	}
}
