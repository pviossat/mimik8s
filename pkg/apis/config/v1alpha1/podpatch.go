package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const PodPatchKind = "PodPatch"

// PodPatch changes the status and the metadata that mimik8s reports for the
// pods of the node that match a label selector. It does not apply to the pod of
// a MirrorPod, which declares its own status.
type PodPatch struct {
	metav1.TypeMeta `json:",inline"`
	Metadata        PodPatchMeta `json:"metadata"`
	Spec            PodPatchSpec `json:"spec"`
}

type PodPatchMeta struct {
	Name string `json:"name"`
}

type PodPatchSpec struct {
	// Namespaces restricts the patch. Empty means all namespaces.
	Namespaces []string `json:"namespaces"`
	// Selector is required. An empty selector matches every pod without a MirrorPod.
	Selector *metav1.LabelSelector `json:"selector"`
	Patch    PodPatchBody          `json:"patch"`
}

type PodPatchBody struct {
	Metadata PodPatchBodyMeta `json:"metadata"`
	// Status is used only to validate the manifest. The merge uses the raw block,
	// because this type cannot distinguish an omitted field from a zero value, such
	// as ready: false.
	Status corev1.PodStatus `json:"status"`
}

type PodPatchBodyMeta struct {
	Annotations map[string]string `json:"annotations"`
	Finalizers  []string          `json:"finalizers"`
}
