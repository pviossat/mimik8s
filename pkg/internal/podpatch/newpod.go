package podpatch

import (
	"encoding/json"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/pviossat/mimik8s/pkg/internal/annotations"
	"github.com/pviossat/mimik8s/pkg/internal/applied"
)

// PreventDeletion is the finalizer that a MirrorPod declares to keep its pod when
// another actor deletes it.
const PreventDeletion = "mimik8s.sh/prevent-deletion"

// NewPod returns the mirror pod to create on the node that owner refers to. The
// status is applied in a later request. hash is the hash of the MirrorPod.
func NewPod(pod *corev1.Pod, hash string, owner metav1.OwnerReference) *corev1.Pod {
	body := pod.DeepCopy()
	body.ResourceVersion = ""
	body.Status = corev1.PodStatus{}
	body.Spec.NodeName = owner.Name
	annotations.SetOwned(&body.ObjectMeta)
	body.Annotations[annotations.Mirror] = hash
	body.Annotations[annotations.Hash] = hash
	body.Annotations[annotations.Source] = "file"

	owner.Controller = new(true)
	body.OwnerReferences = []metav1.OwnerReference{owner}
	return body
}

// ReleaseBody returns the body to send to pods/status to remove the
// PreventDeletion finalizer.
func ReleaseBody() ([]byte, error) {
	return json.Marshal(map[string]any{"metadata": applied.MetaPatch(nil, nil, nil, []string{PreventDeletion})})
}
