package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const MirrorPodKind = "MirrorPod"

// MirrorPod describes a mirror pod that mimik8s creates on the emulated node.
//
// A mirror pod cannot refer to another API object, such as a service account, a
// Secret, a ConfigMap or a PersistentVolumeClaim. The validation rejects the
// fields of the spec that the API server refuses on a mirror pod.
//
// A node cannot update a pod. A change of the spec or the labels deletes the pod
// and creates a new one. A change of the annotations, the finalizers or the status
// is patched in place, through pods/status. PodPatches do not apply.
type MirrorPod struct {
	metav1.TypeMeta `json:",inline"`
	Metadata        MirrorPodMeta `json:"metadata"`
	Spec            MirrorPodSpec `json:"spec"`
}

type MirrorPodMeta struct {
	Name string `json:"name"`
	// Namespace defaults to "default".
	Namespace string `json:"namespace,omitempty"`
}

type MirrorPodSpec struct {
	Template MirrorPodTemplate `json:"template"`
}

type MirrorPodTemplate struct {
	Metadata MirrorPodTemplateMeta `json:"metadata"`
	Spec     corev1.PodSpec        `json:"spec"`
	// Status is merged over the Running status. As in a PodPatch, qosClass and
	// resourceClaimStatuses cannot be set. The merge uses the raw block, which
	// distinguishes an omitted field from a zero value.
	Status corev1.PodStatus `json:"status"`
}

// MirrorPodTemplateMeta has no owner references: the owner is always the node.
type MirrorPodTemplateMeta struct {
	Labels map[string]string `json:"labels,omitempty"`
	// Annotations cannot hold the keys that mimik8s sets, such as
	// kubernetes.io/config.mirror.
	Annotations map[string]string `json:"annotations,omitempty"`
	Finalizers  []string          `json:"finalizers,omitempty"`
}
