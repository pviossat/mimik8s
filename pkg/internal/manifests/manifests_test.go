package manifests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/pviossat/mimik8s/pkg/apis/config/v1alpha1"
	"github.com/pviossat/mimik8s/pkg/internal/podpatch"
	"github.com/pviossat/mimik8s/pkg/internal/testutil"
)

func testManifests() *Manifests {
	return &Manifests{Node: testutil.Node(), PodMetrics: map[string]*v1alpha1.PodMetrics{}}
}

func addPods(t *testing.T, m *Manifests, pods ...*corev1.Pod) {
	t.Helper()
	for _, pod := range pods {
		status, err := podpatch.OverlayFromStatus(pod.Status)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.AddPod(pod, status); err != nil {
			t.Fatal(err)
		}
	}
}

const (
	nodeYAML = "apiVersion: mimik8s.sh/v1alpha1\nkind: EmulatedNode\nmetadata:\n  name: node-a\n"
	podYAML  = "apiVersion: mimik8s.sh/v1alpha1\nkind: MirrorPod\nmetadata:\n  name: p\nspec:\n  template:\n    spec:\n      containers:\n        - name: main\n          image: i\n"

	metricsYAML = "apiVersion: mimik8s.sh/v1alpha1\nkind: PodMetrics\nmetadata:\n  name: p\nspec:\n  containers:\n    - name: main\n"
)

func writeManifests(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestLoadManifestsErrors(t *testing.T) {
	tests := []struct {
		name    string
		files   map[string]string
		wantErr string
	}{
		{"no Node manifest", map[string]string{"pod.yaml": podYAML}, "no EmulatedNode manifest found"},
		{"two Node files", map[string]string{"a.yaml": nodeYAML, "b.yaml": nodeYAML}, "multiple EmulatedNode manifests"},
		{"two Nodes in one file", map[string]string{"a.yaml": nodeYAML + "---\n" + nodeYAML}, "multiple EmulatedNode manifests"},
		{"plain Node", map[string]string{"a.yaml": "apiVersion: v1\nkind: Node\nmetadata:\n  name: node-a\n"}, "use kind EmulatedNode"},
		{"EmulatedNode without name", map[string]string{"a.yaml": "apiVersion: mimik8s.sh/v1alpha1\nkind: EmulatedNode\n"}, "metadata.name: is required"},
		{"EmulatedNode misplaced field", map[string]string{"a.yaml": nodeYAML + "  labels: {a: b}\n"}, "unknown field"},
		{"EmulatedNode condition without status", map[string]string{
			"a.yaml": nodeYAML + "spec: {template: {status: {conditions: [{type: Ready}]}}}\n",
		}, "type and status are required"},
		{"unsupported kind", map[string]string{
			"node.yaml": nodeYAML,
			"cm.yaml":   "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: c\n",
		}, "unsupported manifest kind"},
		{"invalid YAML", map[string]string{"node.yaml": nodeYAML, "bad.yaml": "kind: [\n"}, "bad.yaml"},
		{"duplicate Pod", map[string]string{"node.yaml": nodeYAML, "a.yaml": podYAML, "b.yaml": podYAML}, "multiple MirrorPod manifests for default/p"},
		{"MirrorPod with a misspelled field", map[string]string{"node.yaml": nodeYAML, "a.yaml": podYAML + "          imagePullPolice: Never\n"}, "unknown field"},
		{"plain Pod", map[string]string{"node.yaml": nodeYAML, "a.yaml": "apiVersion: v1\nkind: Pod\nmetadata:\n  name: p\n"}, "use kind MirrorPod"},
		{"MirrorPod with a service account", map[string]string{"node.yaml": nodeYAML, "a.yaml": podYAML + "      serviceAccountName: x\n"}, "spec.template.spec.serviceAccountName: a mirror pod cannot have a service account"},
		{"MirrorPod on another node", map[string]string{"node.yaml": nodeYAML, "a.yaml": podYAML + "      nodeName: node-b\n"}, "spec.template.spec.nodeName: must be the emulated node node-a"},
		{"EmulatedNode with a configSource", map[string]string{"node.yaml": nodeYAML + "spec: {template: {spec: {configSource: {}}}}\n"}, "spec.template.spec.configSource: cannot be set by a node"},
		{"MirrorPod with a reserved annotation", map[string]string{"node.yaml": nodeYAML, "a.yaml": podYAML + "    metadata: {annotations: {kubernetes.io/config.mirror: x}}\n"}, "cannot be set"},
		{"MirrorPod with a qosClass", map[string]string{"node.yaml": nodeYAML, "a.yaml": podYAML + "    status: {qosClass: Burstable}\n"}, "spec.template.status.qosClass"},
		{"MirrorPod without container", map[string]string{"node.yaml": nodeYAML, "a.yaml": "apiVersion: mimik8s.sh/v1alpha1\nkind: MirrorPod\nmetadata:\n  name: p\n"}, "spec.template.spec.containers: is required"},
		{"duplicate PodMetrics", map[string]string{"node.yaml": nodeYAML, "a.yaml": metricsYAML + "---\n" + metricsYAML}, "multiple PodMetrics manifests for default/p"},
		{"PodMetrics with an unknown field", map[string]string{"node.yaml": nodeYAML, "a.yaml": metricsYAML + "window: 10s\n"}, "unknown field"},
		{"PodMetrics without name", map[string]string{
			"node.yaml": nodeYAML, "a.yaml": "apiVersion: mimik8s.sh/v1alpha1\nkind: PodMetrics\n",
		}, "metadata.name: is required"},
		{"PodMetrics without containers", map[string]string{
			"node.yaml": nodeYAML, "a.yaml": "apiVersion: mimik8s.sh/v1alpha1\nkind: PodMetrics\nmetadata:\n  name: p\n",
		}, "spec.containers: is required"},
		{"PodMetrics container without name", map[string]string{"node.yaml": nodeYAML, "a.yaml": metricsYAML + "    - usage: {cpu: 1}\n"}, "spec.containers[1].name: is required"},
		{"PodMetrics duplicate container", map[string]string{"node.yaml": nodeYAML, "a.yaml": metricsYAML + "    - name: main\n"}, "duplicate name main"},
		{"PodMetrics negative usage", map[string]string{"node.yaml": nodeYAML, "a.yaml": metricsYAML + "      usage: {memory: -1Mi}\n"}, "spec.containers[0].usage.memory: cannot be negative"},
		{"EmulatedNode negative usage", map[string]string{"node.yaml": nodeYAML + "spec: {usage: {cpu: -1}}\n"}, "spec.usage.cpu: cannot be negative"},
		{"metrics.k8s.io PodMetrics", map[string]string{
			"node.yaml": nodeYAML, "a.yaml": "apiVersion: metrics.k8s.io/v1beta1\nkind: PodMetrics\nmetadata:\n  name: p\n",
		}, "use kind PodMetrics of mimik8s.sh/v1alpha1"},
		{"metrics.k8s.io NodeMetrics", map[string]string{
			"node.yaml": nodeYAML, "a.yaml": "apiVersion: metrics.k8s.io/v1beta1\nkind: NodeMetrics\nmetadata:\n  name: node-a\n",
		}, "use spec.usage of kind EmulatedNode"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Load(writeManifests(t, tt.files))
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("got error %v, want one containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestLoadManifestsMissingDir(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "missing"))
	if err == nil || !strings.Contains(err.Error(), "read manifests dir") {
		t.Errorf("got error %v, want a read manifests dir error", err)
	}
}

func TestLoadManifestsSkipsOtherFiles(t *testing.T) {
	dir := writeManifests(t, map[string]string{
		"node.yml":   "# Only a comment.\n---\n" + nodeYAML + "---\n",
		"pod.YAML":   podYAML,
		"README.md":  "not a manifest",
		"notes.json": "{}",
	})
	if err := os.Mkdir(filepath.Join(dir, "sub.yaml"), 0o700); err != nil {
		t.Fatal(err)
	}
	m, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Node.Name != "node-a" || len(m.Desired) != 1 {
		t.Errorf("got node %q and %d pods, want node node-a and 1 pod", m.Node.Name, len(m.Desired))
	}
}

// TestLoadExamples checks that the published examples are valid. No other test uses them.
func TestLoadExamples(t *testing.T) {
	if _, err := Load("../../../examples"); err != nil {
		t.Fatal(err)
	}
}

func mustPatch(t *testing.T, name, body string) *PodPatch {
	t.Helper()
	p, err := DecodePodPatch(testutil.PodPatchYAML(name, body))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestPodManifestKeepsOmittedContainerFields checks that the status block of a
// pod manifest changes only the fields that it contains.
func TestPodManifestKeepsOmittedContainerFields(t *testing.T) {
	m, err := Load(writeManifests(t, map[string]string{
		"node.yaml": nodeYAML,
		"pod.yaml":  podYAML + "    status:\n      containerStatuses:\n        - name: main\n          restartCount: 5\n",
	}))
	if err != nil {
		t.Fatal(err)
	}
	dp := m.Desired["default/p"]
	st, _, err := podpatch.Build(dp.Pod, metav1.Now(), dp.Patch.Status)
	if err != nil {
		t.Fatal(err)
	}
	c := st.ContainerStatuses[0]
	if !c.Ready || c.Image != "i" || c.RestartCount != 5 || c.State.Running == nil {
		t.Errorf("container status = %+v", c)
	}
}

func TestPodHashCoversSpecAndLabels(t *testing.T) {
	a, b := testutil.Pod("a"), testutil.Pod("a")
	b.Status.PodIP = "10.0.0.1"
	ha, _ := hashPod(a)
	hb, _ := hashPod(b)
	if ha != hb {
		t.Errorf("status changed the hash")
	}
	b.Annotations, b.Finalizers = map[string]string{"x": "y"}, []string{"f"}
	if hb, _ = hashPod(b); ha != hb {
		t.Errorf("a field patched in place changed the hash")
	}
	b.Labels["x"] = "y"
	if hb, _ = hashPod(b); ha == hb {
		t.Errorf("a label did not change the hash")
	}
}
