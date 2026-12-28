package manifests

import (
	"cmp"
	"encoding/json"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/yaml"

	"github.com/pviossat/mimik8s/pkg/internal/apis/config"
	"github.com/pviossat/mimik8s/pkg/internal/podpatch"
)

// decodeMirrorPod returns the pod to create, and its status block as written in
// the manifest.
func decodeMirrorPod(doc []byte) (*corev1.Pod, podpatch.Overlay, error) {
	mp, err := config.DecodeMirrorPod(doc)
	if err != nil {
		return nil, nil, err
	}
	t := mp.Spec.Template
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:        mp.Metadata.Name,
			Namespace:   cmp.Or(mp.Metadata.Namespace, metav1.NamespaceDefault),
			Labels:      t.Metadata.Labels,
			Annotations: t.Metadata.Annotations,
			Finalizers:  t.Metadata.Finalizers,
		},
		Status: t.Status,
	}
	// The template spec has the same JSON format as a PodSpec.
	spec, err := json.Marshal(t.Spec)
	if err != nil {
		return nil, nil, err
	}
	if err := yaml.UnmarshalStrict(spec, &pod.Spec); err != nil {
		return nil, nil, fmt.Errorf("convert spec.template.spec: %w", err)
	}

	status, err := statusBlock(doc, "spec", "template")
	return pod, status, err
}

// statusBlock returns the pod status as written in the manifest, in the object
// at the given path. Unlike the decoded status, it distinguishes an omitted
// field from a zero value.
func statusBlock(doc []byte, path ...string) (podpatch.Overlay, error) {
	var obj map[string]any
	if err := yaml.Unmarshal(doc, &obj); err != nil {
		return nil, err
	}
	for _, field := range path {
		obj, _ = obj[field].(map[string]any)
	}
	status, _ := obj["status"].(map[string]any)
	return podpatch.Overlay(status).WithoutNulls(), nil
}
