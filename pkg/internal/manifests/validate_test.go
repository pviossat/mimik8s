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
		"pod.yaml": podYAML + "          imagePullPolice: Never\n          ports: {}\n    status:\n      podIp: 10.0.0.1\n" +
			"---\n" + strings.Replace(podYAML, "name: p", "name: Bad_Name", 1),
		"syntax.yaml": "a: b\nc: [\n",
	})
	want := []string{
		"node.yaml:8 spec.usage.cpu",
		"node.yaml:8 spec.usage.memory",
		"pod.yaml:11 spec.template.spec.containers[0].imagePullPolice",
		"pod.yaml:12 spec.template.spec.containers[0].ports",
		"pod.yaml:14 spec.template.status.podIp",
		"pod.yaml:19 metadata.name",
	}
	if r.Valid || len(errs) != 7 || !slices.Equal(errs[:6], want) || !strings.HasPrefix(errs[6], "syntax.yaml:") {
		t.Errorf("errors =\n%s\nwant\n%s\nand one in syntax.yaml", strings.Join(errs, "\n"), strings.Join(want, "\n"))
	}
	if !strings.Contains(r.Errors[2].Hint, "imagePullPolicy") || !strings.Contains(r.Errors[4].Hint, "podIP") {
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

// TestValidateMirrorPodSpec checks the fields that the API server refuses on a
// mirror pod.
func TestValidateMirrorPodSpec(t *testing.T) {
	const c = "containers[0]."
	for _, tt := range []struct{ yaml, want string }{
		{"      serviceAccount: x\n", "serviceAccount"},
		{"      imagePullSecrets: [{name: x}]\n", "imagePullSecrets[0]"},
		{"      resourceClaims: [{name: x}]\n", "resourceClaims"},
		{"      ephemeralContainers: [{name: x}]\n", "ephemeralContainers"},
		{"      schedulingGates: [{name: x}]\n", "schedulingGates"},
		{"      overhead: {cpu: 1}\n", "overhead"},
		{"          envFrom: [{secretRef: {name: x}}]\n", c + "envFrom[0].secretRef"},
		{"          envFrom: [{configMapRef: {name: x}}]\n", c + "envFrom[0].configMapRef"},
		{"          env: [{name: A, valueFrom: {secretKeyRef: {name: x, key: k}}}]\n", c + "env[0].valueFrom.secretKeyRef"},
		{"          env: [{name: A, valueFrom: {configMapKeyRef: {name: x, key: k}}}]\n", c + "env[0].valueFrom.configMapKeyRef"},
		{"      initContainers: [{name: a, image: i, envFrom: [{secretRef: {name: x}}]}]\n", "initContainers[0].envFrom[0].secretRef"},
		{volume("configMap: {name: x}"), "volumes[0].configMap"},
		{volume("secret: {secretName: x}"), "volumes[0].secret"},
		{volume("csi: {driver: x}"), "volumes[0].csi"},
		{volume("glusterfs: {endpoints: x, path: p}"), "volumes[0].glusterfs"},
		{volume("persistentVolumeClaim: {claimName: x}"), "volumes[0].persistentVolumeClaim"},
		{volume("ephemeral: {}"), "volumes[0].ephemeral"},
		{volume("azureFile: {secretName: x, shareName: s}"), "volumes[0].azureFile"},
		{volume("cephfs: {monitors: [m], secretRef: {name: x}}"), "volumes[0].cephfs.secretRef"},
		{volume("cinder: {volumeID: v, secretRef: {name: x}}"), "volumes[0].cinder.secretRef"},
		{volume("flexVolume: {driver: d, secretRef: {name: x}}"), "volumes[0].flexVolume.secretRef"},
		{volume("rbd: {monitors: [m], image: i, secretRef: {name: x}}"), "volumes[0].rbd.secretRef"},
		{volume("scaleIO: {gateway: g, system: s, secretRef: {name: x}}"), "volumes[0].scaleIO.secretRef"},
		{volume("iscsi: {targetPortal: t, iqn: q, lun: 0, secretRef: {name: x}}"), "volumes[0].iscsi.secretRef"},
		{volume("storageos: {secretRef: {name: x}}"), "volumes[0].storageos.secretRef"},
		{volume("projected: {sources: [{downwardAPI: {}}, {serviceAccountToken: {path: p}}]}"), "volumes[0].projected.sources[1]"},
	} {
		t.Run(tt.want, func(t *testing.T) {
			_, errs, _ := places(t, map[string]string{"node.yaml": nodeYAML, "x.yaml": podYAML + tt.yaml})
			if want := []string{"x.yaml:11 spec.template.spec." + tt.want}; !slices.Equal(errs, want) {
				t.Errorf("errors = %v, want %v", errs, want)
			}
		})
	}
}

func volume(source string) string { return "      volumes: [{name: v, " + source + "}]\n" }

func TestValidateAcceptsCoreFields(t *testing.T) {
	for _, yaml := range []string{
		"          envFrom: []\n",
		"          env: [{name: A, valueFrom: {secretKeyRef: {name: \"\", key: k}}}]\n",
		"      resources: {requests: {cpu: 1}}\n",
		"      hostnameOverride: h\n",
		"      priority: 0\n",
		"      automountServiceAccountToken: false\n",
		"      nodeName: node-a\n",
		"      runtimeClassName: r\n      overhead: {cpu: 1}\n",
		volume("iscsi: {targetPortal: t, iqn: q, lun: 0}"),
		volume("projected: {sources: [{downwardAPI: {}}]}"),
	} {
		if _, errs, _ := places(t, map[string]string{"node.yaml": nodeYAML, "x.yaml": podYAML + yaml}); len(errs) > 0 {
			t.Errorf("errors = %v for\n%s", errs, yaml)
		}
	}
}
