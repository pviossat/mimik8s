package manifests

import (
	"slices"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/pviossat/mimik8s/pkg/apis/config/v1alpha1"
	"github.com/pviossat/mimik8s/pkg/internal/nodepatch"
)

func newNode(en *v1alpha1.EmulatedNode) *corev1.Node {
	t := en.Spec.Template
	n := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name:        en.Metadata.Name,
			Labels:      t.Metadata.Labels,
			Annotations: t.Metadata.Annotations,
			Finalizers:  t.Metadata.Finalizers,
		},
		Spec:   t.Spec,
		Status: t.Status,
	}
	// As the API server does, podCIDR wins over podCIDRs if they differ.
	if cidr := n.Spec.PodCIDR; cidr != "" && (len(n.Spec.PodCIDRs) == 0 || n.Spec.PodCIDRs[0] != cidr) {
		n.Spec.PodCIDRs = []string{cidr}
	}
	if len(n.Spec.PodCIDRs) > 0 {
		n.Spec.PodCIDR = n.Spec.PodCIDRs[0]
	}
	return n
}

// declaredUnschedulable returns nil if the manifest omits the field.
func declaredUnschedulable(doc []byte, spec corev1.NodeSpec) (*bool, error) {
	raw, err := rawBlock(doc, "spec", "template", "spec")
	if err != nil || raw["unschedulable"] == nil {
		return nil, err
	}
	return &spec.Unschedulable, nil
}

// DropRestrictedLabels removes the node labels that the NodeRestriction
// admission plugin does not let a node set. A single restricted label makes the
// whole request fail.
func (m *Manifests) DropRestrictedLabels() {
	for key := range m.Node.Labels {
		if nodepatch.RestrictedLabel(key) {
			delete(m.Node.Labels, key)
			m.DroppedLabels = append(m.DroppedLabels, key)
		}
	}
	slices.Sort(m.DroppedLabels)
}
