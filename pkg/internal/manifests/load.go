package manifests

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	sigsyaml "sigs.k8s.io/yaml"

	"github.com/pviossat/mimik8s/pkg/apis/config/v1alpha1"
	"github.com/pviossat/mimik8s/pkg/internal/apis/config"
	"github.com/pviossat/mimik8s/pkg/internal/nodepatch"
)

// InvalidError reports invalid manifests, with all the errors found in them.
type InvalidError struct {
	Hash   string
	Issues config.Issues
}

func (e *InvalidError) Error() string {
	return fmt.Sprintf("manifests %s: %v", e.Hash, e.Issues)
}

// Report is the result of Validate.
type Report struct {
	Valid bool   `json:"valid"`
	Hash  string `json:"hash"`
	// Errors lists the reasons why mimik8s rejects the manifests.
	Errors []config.Issue `json:"errors"`
	// Warnings lists the settings that are valid, but that probably do not have the
	// intended effect.
	Warnings []config.Issue `json:"warnings"`
}

// Load reads the manifests of a directory. It returns an InvalidError, unless
// the directory cannot be read.
func Load(dir string) (*Manifests, error) {
	l, err := load(dir)
	if err != nil {
		return nil, err
	}
	if len(l.errors) > 0 {
		return nil, &InvalidError{Hash: l.out.Hash, Issues: l.errors}
	}
	return l.out, nil
}

// Validate performs the same checks as Load on the manifests of a directory. It
// does not connect to a cluster.
func Validate(dir string) (*Report, error) {
	l, err := load(dir)
	if err != nil {
		return nil, err
	}
	// A run reports the labels itself, as it knows its credentials.
	l.warnRestrictedLabels()
	byPlace := func(a, b config.Issue) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line))
	}
	warnings := append(config.Issues{}, l.out.Warnings...) // non-nil, so that the JSON is [] instead of null
	slices.SortStableFunc(l.errors, byPlace)
	slices.SortStableFunc(warnings, byPlace)
	return &Report{
		Valid:    len(l.errors) == 0,
		Hash:     l.out.Hash,
		Errors:   append(config.Issues{}, l.errors...),
		Warnings: warnings,
	}, nil
}

// document is one YAML document of a file. Its text is prefixed with one empty
// line for each line that precedes it in the file, so that the line numbers
// from every parser match the file.
type document struct {
	file string
	kind string
	text []byte
}

func (d *document) issue(path, format string, args ...any) config.Issue {
	return config.Issue{
		File: d.file, Line: config.Line(d.text, path), Kind: d.kind,
		Path: path, Message: fmt.Sprintf(format, args...),
	}
}

type loader struct {
	out    *Manifests
	hash   hash.Hash
	errors config.Issues

	hasNode bool // true even if the node manifest is invalid
	node    *document
	pods    map[string]*document // indexed by ns/name, like the next two maps
	metrics map[string]*document
	patches map[string]*document
}

func load(dir string) (*loader, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read manifests dir: %w", err)
	}
	l := &loader{
		out: &Manifests{
			PodMetrics: map[string]*v1alpha1.PodMetrics{},
		},
		hash:    sha256.New(),
		pods:    map[string]*document{},
		metrics: map[string]*document{},
		patches: map[string]*document{},
	}
	for _, entry := range entries {
		name := entry.Name()
		ext := strings.ToLower(filepath.Ext(name))
		switch {
		case strings.HasPrefix(name, ".") && entry.IsDir():
		case entry.IsDir():
			l.out.Warnings = append(l.out.Warnings, config.Issue{File: name, Message: "ignored: mimik8s does not read subdirectories"})
		case ext == ".json":
			l.out.Warnings = append(l.out.Warnings, config.Issue{File: name, Message: "ignored: mimik8s only reads .yaml and .yml files"})
		case ext == ".yaml" || ext == ".yml":
			l.readFile(dir, name)
		}
	}
	l.out.Hash = hex.EncodeToString(l.hash.Sum(nil))[:8]

	if !l.hasNode {
		l.errors = append(l.errors, config.Issue{
			Message: fmt.Sprintf("no EmulatedNode manifest found in %s", dir),
			Hint:    "exactly one is required",
		})
	}
	l.checkNodeNames()
	l.warnMetricsContainers()
	return l, nil
}

func (l *loader) readFile(dir, name string) {
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		l.errors = append(l.errors, config.Issue{File: name, Message: fmt.Sprintf("read the file: %v", err)})
		return
	}
	_, _ = fmt.Fprintf(l.hash, "%s\n%d\n", name, len(raw))
	_, _ = l.hash.Write(raw)
	for _, text := range splitDocuments(raw) {
		l.decode(&document{file: name, text: text})
	}
}

var separator = regexp.MustCompile(`(?m)^---[ \t]*(#.*)?\r?$`)

func splitDocuments(raw []byte) [][]byte {
	var out [][]byte
	start := 0
	add := func(end int) {
		lines := bytes.Count(raw[:start], []byte("\n"))
		out = append(out, append(bytes.Repeat([]byte("\n"), lines), raw[start:end]...))
	}
	for _, at := range separator.FindAllIndex(raw, -1) {
		add(at[0])
		start = at[1]
	}
	add(len(raw))
	return out
}

func (l *loader) decode(d *document) {
	// Skip a document that is empty or that contains only comments.
	if raw, err := sigsyaml.YAMLToJSON(d.text); err == nil && string(raw) == "null" {
		return
	}
	// If the YAML is invalid, the kind is empty, and the error is reported below.
	var meta metav1.TypeMeta
	yamlErr := sigsyaml.Unmarshal(d.text, &meta)
	d.kind = meta.Kind

	var err error
	switch {
	case yamlErr != nil:
		_, err = config.DecodeEmulatedNode(d.text) // to get the line number of the error
	case meta.APIVersion == v1alpha1.APIVersion && meta.Kind == v1alpha1.EmulatedNodeKind:
		err = l.addNode(d)
	case meta.APIVersion == v1alpha1.APIVersion && meta.Kind == v1alpha1.MirrorPodKind:
		err = l.addPod(d)
	case meta.APIVersion == v1alpha1.APIVersion && meta.Kind == v1alpha1.PodPatchKind:
		err = l.addPatch(d)
	case meta.APIVersion == v1alpha1.APIVersion && meta.Kind == v1alpha1.PodMetricsKind:
		err = l.addMetrics(d)
	default:
		err = config.Issues{unsupportedKind(d, meta)}
	}

	var issues config.Issues
	if err != nil && !errors.As(err, &issues) {
		issues = config.Issues{d.issue("", "%v", err)}
	}
	for _, issue := range issues {
		issue.File, issue.Kind = d.file, d.kind
		l.errors = append(l.errors, issue)
	}
}

func unsupportedKind(d *document, meta metav1.TypeMeta) config.Issue {
	issue := d.issue("kind", "unsupported manifest kind %s of %q", cmp.Or(meta.Kind, `""`), meta.APIVersion)
	isMetrics := strings.HasPrefix(meta.APIVersion, "metrics.k8s.io/")
	switch {
	case meta.APIVersion == "v1" && meta.Kind == "Node":
		issue.Hint = "use kind " + v1alpha1.EmulatedNodeKind + " of " + v1alpha1.APIVersion
	case meta.APIVersion == "v1" && meta.Kind == "Pod":
		issue.Hint = "use kind " + v1alpha1.MirrorPodKind + " of " + v1alpha1.APIVersion
	case isMetrics && meta.Kind == "NodeMetrics":
		issue.Hint = "use spec.usage of kind " + v1alpha1.EmulatedNodeKind + " of " + v1alpha1.APIVersion
	case isMetrics && meta.Kind == "PodMetrics":
		issue.Hint = "use kind " + v1alpha1.PodMetricsKind + " of " + v1alpha1.APIVersion
	default:
		issue.Hint = fmt.Sprintf("use kind %s, %s, %s or %s of %s", v1alpha1.EmulatedNodeKind, v1alpha1.MirrorPodKind,
			v1alpha1.PodPatchKind, v1alpha1.PodMetricsKind, v1alpha1.APIVersion)
	}
	return issue
}

// duplicate reports an error if an object has more than one manifest.
func duplicate(d, first *document, what string) error {
	return config.Issues{d.issue("metadata.name", "multiple %s, the first is in %s:%d", what, first.file, config.Line(first.text, "metadata.name"))}
}

func (l *loader) addNode(d *document) error {
	l.hasNode = true
	en, err := config.DecodeEmulatedNode(d.text)
	if err != nil {
		return err
	}
	if l.node != nil {
		return duplicate(d, l.node, "EmulatedNode manifests: run one mimik8s per node")
	}
	unschedulable, err := declaredUnschedulable(d.text, en.Spec.Template.Spec)
	if err != nil {
		return err
	}
	l.node = d
	l.out.Node = newNode(en)
	l.out.Unschedulable = unschedulable
	l.out.NodeUsage = en.Spec.Usage
	for i, c := range en.Spec.Template.Status.Conditions {
		l.warnConditionStatus(d, "spec.template.status", i, c.Status)
	}
	return nil
}

func (l *loader) addPod(d *document) error {
	pod, status, err := decodeMirrorPod(d.text)
	if err != nil {
		return err
	}
	key := PodKey(pod.Namespace, pod.Name)
	if first := l.pods[key]; first != nil {
		return duplicate(d, first, "MirrorPod manifests for "+key)
	}
	unknown, err := l.out.AddPod(pod, status)
	if err != nil {
		return err
	}
	l.pods[key] = d
	for _, name := range unknown {
		l.warn(d, "spec.template.status", "the pod has no container %q, its status is skipped", name)
	}
	l.warnPodStatus(d, "spec.template.status", pod.Status)
	return nil
}

func (l *loader) addPatch(d *document) error {
	p, err := DecodePodPatch(d.text)
	if err != nil {
		return err
	}
	if first := l.patches[p.Name]; first != nil {
		return duplicate(d, first, "PodPatch manifests named "+p.Name)
	}
	l.patches[p.Name] = d
	i, _ := slices.BinarySearchFunc(l.out.PodPatches, p.Name, func(a *PodPatch, name string) int { return cmp.Compare(a.Name, name) })
	l.out.PodPatches = slices.Insert(l.out.PodPatches, i, p)
	l.warnPodStatus(d, "spec.patch.status", p.status)
	if phase := p.status.Phase; phase == corev1.PodFailed || phase == corev1.PodSucceeded {
		l.warn(d, "spec.patch.status.phase", "PodPatch %s sets the phase %s: a controller such as a ReplicaSet replaces these pods, and the new pods match again", p.Name, phase)
	}
	return nil
}

func (l *loader) addMetrics(d *document) error {
	pm, err := config.DecodePodMetrics(d.text)
	if err != nil {
		return err
	}
	key := PodKey(cmp.Or(pm.Metadata.Namespace, metav1.NamespaceDefault), pm.Metadata.Name)
	if first := l.metrics[key]; first != nil {
		return duplicate(d, first, "PodMetrics manifests for "+key)
	}
	l.metrics[key] = d
	l.out.PodMetrics[key] = pm
	return nil
}

func (l *loader) warn(d *document, path, format string, args ...any) {
	l.out.Warnings = append(l.out.Warnings, d.issue(path, format, args...))
}

// warnPodStatus warns about the values of a pod status that no kubelet reports.
// path is the path of the status.
func (l *loader) warnPodStatus(d *document, path string, st corev1.PodStatus) {
	switch st.Phase {
	case "", corev1.PodPending, corev1.PodRunning, corev1.PodSucceeded, corev1.PodFailed, corev1.PodUnknown:
	default:
		l.warn(d, path+".phase", "%q is not Pending, Running, Succeeded, Failed or Unknown", st.Phase)
	}
	for i, c := range st.Conditions {
		if c.Status != "" { // an omitted status keeps its value
			l.warnConditionStatus(d, path, i, c.Status)
		}
	}
}

func (l *loader) warnConditionStatus(d *document, path string, i int, status corev1.ConditionStatus) {
	switch status {
	case corev1.ConditionTrue, corev1.ConditionFalse, corev1.ConditionUnknown:
	default:
		l.warn(d, fmt.Sprintf("%s.conditions[%d].status", path, i), "%q is not True, False or Unknown", status)
	}
}

// checkNodeNames rejects the pods bound to another node: a node can only create
// pods on itself.
func (l *loader) checkNodeNames() {
	if l.node == nil {
		return
	}
	for _, key := range slices.Sorted(maps.Keys(l.pods)) {
		if name := l.out.Desired[key].Pod.Spec.NodeName; name != "" && name != l.out.Node.Name {
			l.errors = append(l.errors, l.pods[key].issue("spec.template.spec.nodeName", "must be the emulated node %s, or omitted", l.out.Node.Name))
		}
	}
}

// warnMetricsContainers warns about usage that is declared for containers that
// a MirrorPod does not have. The containers of other pods are not known at load
// time.
func (l *loader) warnMetricsContainers() {
	for _, key := range slices.Sorted(maps.Keys(l.out.PodMetrics)) {
		dp := l.out.Desired[key]
		if dp == nil {
			continue
		}
		for i, c := range l.out.PodMetrics[key].Spec.Containers {
			if !slices.ContainsFunc(dp.Pod.Spec.Containers, func(pc corev1.Container) bool { return pc.Name == c.Name }) {
				l.warn(l.metrics[key], fmt.Sprintf("spec.containers[%d].name", i), "the MirrorPod %s has no container %q, its usage is skipped", key, c.Name)
			}
		}
	}
}

func (l *loader) warnRestrictedLabels() {
	if l.node == nil {
		return
	}
	for _, key := range slices.Sorted(maps.Keys(l.out.Node.Labels)) {
		if nodepatch.RestrictedLabel(key) {
			l.warn(l.node, "spec.template.metadata.labels."+key, "not applied with the credentials of the node: a node may not set this label on itself")
		}
	}
}
