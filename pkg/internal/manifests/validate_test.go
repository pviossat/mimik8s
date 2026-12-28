package manifests

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/pviossat/mimik8s/pkg/internal/testutil"
)

func places(t *testing.T, files map[string]string) (r *Report, errs, warnings []string) {
	t.Helper()
	r, err := Validate(writeManifests(t, files))
	if err != nil {
		t.Fatal(err)
	}
	for _, issue := range r.Errors {
		errs = append(errs, fmt.Sprintf("%s:%d %s", issue.File, issue.Line, issue.Path))
	}
	for _, issue := range r.Warnings {
		warnings = append(warnings, fmt.Sprintf("%s:%d %s", issue.File, issue.Line, issue.Path))
	}
	return r, errs, warnings
}

func TestValidateReportsEveryError(t *testing.T) {
	r, errs, _ := places(t, map[string]string{
		"node.yaml": "# comment\n---\n" + nodeYAML + "spec:\n  usage: {cpu: 100x, memory: 1Gu}\n",
		"pod.yaml": podYAML + "          envFrom: []\n          ports: {}\n    status:\n      podIp: 10.0.0.1\n" +
			"---\n" + strings.Replace(podYAML, "name: p", "name: Bad_Name", 1),
		"syntax.yaml": "a: b\nc: [\n",
	})
	want := []string{
		"node.yaml:8 spec.usage.cpu",
		"node.yaml:8 spec.usage.memory",
		"pod.yaml:11 spec.template.spec.containers[0].envFrom",
		"pod.yaml:12 spec.template.spec.containers[0].ports",
		"pod.yaml:14 spec.template.status.podIp",
		"pod.yaml:19 metadata.name",
	}
	if r.Valid || len(errs) != 7 || !slices.Equal(errs[:6], want) || !strings.HasPrefix(errs[6], "syntax.yaml:") {
		t.Errorf("errors =\n%s\nwant\n%s\nand one in syntax.yaml", strings.Join(errs, "\n"), strings.Join(want, "\n"))
	}
	if !strings.Contains(r.Errors[2].Hint, "Secret") || !strings.Contains(r.Errors[4].Hint, "podIP") {
		t.Errorf("hints = %q and %q", r.Errors[2].Hint, r.Errors[4].Hint)
	}
}

func TestValidateWarnings(t *testing.T) {
	r, errs, warnings := places(t, map[string]string{
		"node.yaml":    nodeYAML + "spec:\n  template:\n    metadata:\n      labels:\n        node-role.kubernetes.io/worker: \"\"\n",
		"pod.yaml":     podYAML + "    status:\n      phase: Started\n      containerStatuses: [{name: nope}]\n",
		"metrics.yaml": strings.Replace(metricsYAML, "name: main", "name: nope", 1),
		"x.json":       "{}",
	})
	want := []string{
		"metrics.yaml:7 spec.containers[0].name",
		"node.yaml:9 spec.template.metadata.labels.node-role.kubernetes.io/worker",
		"pod.yaml:11 spec.template.status",
		"pod.yaml:12 spec.template.status.phase",
		"x.json:0 ",
	}
	if !r.Valid || len(errs) > 0 || !slices.Equal(warnings, want) {
		t.Errorf("errors %v, warnings\n%s\nwant\n%s", errs, strings.Join(warnings, "\n"), strings.Join(want, "\n"))
	}
}

// TestLoadConvertsScalars checks that the field check accepts the same scalar
// values as the decoder.
func TestLoadConvertsScalars(t *testing.T) {
	m, err := Load(writeManifests(t, map[string]string{
		"node.yaml": nodeYAML + "spec: {usage: {cpu: 1}, template: {metadata: {labels: &l {a: 1, b: true}, annotations: *l}}}\n",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if m.Node.Labels["a"] != "1" || m.Node.Annotations["b"] != "true" {
		t.Errorf("labels = %v, annotations = %v", m.Node.Labels, m.Node.Annotations)
	}
}

func TestHashFollowsTheFiles(t *testing.T) {
	hash := func(node string) string {
		r, _, _ := places(t, map[string]string{"node.yaml": node})
		return r.Hash
	}
	if a, b := hash(nodeYAML), hash(nodeYAML); a != b {
		t.Errorf("same files, hashes %s and %s", a, b)
	}
	if hash(nodeYAML) == hash(nodeYAML+"bad: [") {
		t.Error("different files, same hash")
	}
}

// TestValidatePodStatus checks that both kinds that declare a pod status reject
// the lists that cannot be merged.
func TestValidatePodStatus(t *testing.T) {
	const invalid = "[{status: \"True\"}, {type: A, reason: r}, {type: A}], containerStatuses: [{ready: false}]}"
	pod := func(st string) string { return podYAML + "    status: " + st + "\n" }
	patch := func(st string) string { return string(testutil.PodPatchYAML("p", "    status: "+st+"\n")) }
	for name, tt := range map[string]struct{ file, prefix string }{
		"MirrorPod": {pod("{conditions: " + invalid), "spec.template.status."},
		"PodPatch":  {patch("{conditions: " + invalid), "spec.patch.status."},
	} {
		t.Run(name, func(t *testing.T) {
			r, _, _ := places(t, map[string]string{"node.yaml": nodeYAML, "x.yaml": tt.file})
			var got []string
			for _, issue := range r.Errors {
				got = append(got, issue.Path)
			}
			want := []string{tt.prefix + "conditions[0].type", tt.prefix + "conditions[2].type", tt.prefix + "containerStatuses[0].name"}
			if !slices.Equal(got, want) {
				t.Errorf("errors = %v, want %v", got, want)
			}
		})
	}

	const odd = "{conditions: [{type: A, reason: r}, {type: B, status: \"Yes\"}]}"
	for name, tt := range map[string]struct{ file, want string }{
		"MirrorPod": {pod(odd), "spec.template.status.conditions[1].status"},
		"PodPatch":  {patch(odd), "spec.patch.status.conditions[1].status"},
	} {
		t.Run(name+" warning", func(t *testing.T) {
			r, _, _ := places(t, map[string]string{"node.yaml": nodeYAML, "x.yaml": tt.file})
			if !r.Valid || len(r.Warnings) != 1 || r.Warnings[0].Path != tt.want {
				t.Errorf("report = %+v, want one warning on %s", r, tt.want)
			}
		})
	}
}
