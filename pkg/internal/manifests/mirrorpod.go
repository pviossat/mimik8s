package manifests

import (
	"cmp"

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
		Spec:   t.Spec,
		Status: t.Status,
	}
	status, err := statusBlock(doc, "spec", "template")
	return pod, status, err
}

// statusBlock returns the pod status as written in the manifest, in the object
// at the given path.
func statusBlock(doc []byte, path ...string) (podpatch.Overlay, error) {
	status, err := rawBlock(doc, append(path, "status")...)
	return podpatch.Overlay(status).WithoutNulls(), err
}

// rawBlock returns the object at the given path, as written in the manifest.
// Unlike the decoded types, it distinguishes an omitted field from a zero value.
func rawBlock(doc []byte, path ...string) (map[string]any, error) {
	var obj map[string]any
	if err := yaml.Unmarshal(doc, &obj); err != nil {
		return nil, err
	}
	for _, field := range path {
		obj, _ = obj[field].(map[string]any)
	}
	return obj, nil
}
