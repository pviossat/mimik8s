// Package manifests loads the manifests directory and compares its versions.
package manifests

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/pviossat/mimik8s/pkg/apis/config/v1alpha1"
	"github.com/pviossat/mimik8s/pkg/internal/apis/config"
	"github.com/pviossat/mimik8s/pkg/internal/podpatch"
)

type Manifests struct {
	// Hash identifies the content of the files. Log messages include it to show
	// which version they refer to.
	Hash string
	// Warnings lists the settings that are valid, but that probably do not have the
	// intended effect.
	Warnings config.Issues

	Node *corev1.Node
	// Unschedulable is nil when the manifest leaves the field to other actors.
	Unschedulable *bool
	// DroppedLabels are the node labels removed by DropRestrictedLabels.
	DroppedLabels []string

	// PodPatches are sorted by name, which is the order in which they apply.
	PodPatches []*PodPatch
	// Desired holds the pods of the MirrorPods by ns/name. AddPod fills it.
	Desired map[string]*DesiredPod

	// NodeUsage and PodMetrics hold the declared usage. PodMetrics is indexed by
	// ns/name. Omitted values fall back to the node status and to the pod spec.
	NodeUsage  v1alpha1.Usage
	PodMetrics map[string]*v1alpha1.PodMetrics
}

// DesiredPod is a pod from the manifests, with the state that mimik8s maintains
// for it.
type DesiredPod struct {
	Pod *corev1.Pod
	// Hash is the value of the config.hash annotation. It changes when a field
	// changes that cannot be updated without recreating the pod.
	Hash string
	// Patch holds the fields that are patched in place: the annotations, the
	// finalizers and the status.
	Patch *podpatch.Patch
}

// AddPod adds the pod of a MirrorPod to Desired. The pod must have a namespace.
// status is its status block as written in the manifest. unknown lists the
// containers that are in the status but not in the spec.
func (m *Manifests) AddPod(pod *corev1.Pod, status podpatch.Overlay) (unknown []string, err error) {
	key := PodKey(pod.Namespace, pod.Name)
	// Detect a status that cannot be merged at load time, instead of at each sync.
	if _, unknown, err = podpatch.Build(pod, metav1.Now(), status); err != nil {
		return nil, fmt.Errorf("merge status of pod %s: %w", key, err)
	}
	hash, err := hashPod(pod)
	if err != nil {
		return nil, fmt.Errorf("hash pod %s: %w", key, err)
	}
	if m.Desired == nil {
		m.Desired = map[string]*DesiredPod{}
	}
	m.Desired[key] = &DesiredPod{
		Pod:   pod,
		Hash:  hash,
		Patch: &podpatch.Patch{Annotations: pod.Annotations, Finalizers: pod.Finalizers, Status: status},
	}
	return unknown, nil
}

func SplitPodKey(key string) (string, string) {
	ns, name, _ := strings.Cut(key, "/")
	return ns, name
}

// hashPod hashes the name, the namespace, the labels and the spec of the pod. A
// kubelet hashes the whole static pod into kubernetes.io/config.hash. mimik8s
// excludes the annotations, the finalizers and the status, because it patches
// them in place.
func hashPod(pod *corev1.Pod) (string, error) {
	p := pod.DeepCopy()
	p.Annotations, p.Finalizers, p.Status = nil, nil, corev1.PodStatus{}
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])[:32], nil
}

// MatchingPatches returns the PodPatches that match a pod without a MirrorPod,
// in the order in which they apply.
func (m *Manifests) MatchingPatches(pod *corev1.Pod) []*podpatch.Patch {
	var out []*podpatch.Patch
	for _, p := range m.PodPatches {
		if p.matches(pod) {
			out = append(out, &p.Patch)
		}
	}
	return out
}

func PodKey(ns, name string) string { return ns + "/" + name }
