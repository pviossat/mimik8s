// Package testutil provides fixtures that several test packages share.
package testutil

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Pod returns a pod of the default namespace, with one container named main.
func Pod(name string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default", Labels: map[string]string{"app": "a"}},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "main", Image: "pause:1"}}},
	}
}

func Node() *corev1.Node {
	return &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "n", Labels: map[string]string{"k": "v"}}}
}

// PodPatchYAML returns a PodPatch manifest that matches every pod. The body is
// the content of spec.patch, indented by four spaces.
func PodPatchYAML(name, body string) []byte {
	return []byte("apiVersion: mimik8s.sh/v1alpha1\nkind: PodPatch\nmetadata:\n  name: " + name +
		"\nspec:\n  selector: {}\n  patch:\n" + body)
}
