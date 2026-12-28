package manifests

import (
	"fmt"
	"slices"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"sigs.k8s.io/yaml"

	"github.com/pviossat/mimik8s/pkg/internal/apis/config"
	"github.com/pviossat/mimik8s/pkg/internal/podpatch"
)

// PodPatch is a decoded PodPatch, ready to be matched and applied.
type PodPatch struct {
	podpatch.Patch
	namespaces []string
	selector   labels.Selector
	status     corev1.PodStatus // decoded, only used for the warnings
	source     string           // the manifest as JSON, used to detect changes
}

func (p *PodPatch) matches(pod *corev1.Pod) bool {
	return (len(p.namespaces) == 0 || slices.Contains(p.namespaces, pod.Namespace)) &&
		p.selector.Matches(labels.Set(pod.Labels))
}

func equalPodPatches(a, b []*PodPatch) bool {
	return slices.EqualFunc(a, b, func(x, y *PodPatch) bool { return x.source == y.source })
}

func DecodePodPatch(doc []byte) (*PodPatch, error) {
	pp, err := config.DecodePodPatch(doc)
	if err != nil {
		return nil, err
	}
	selector, err := metav1.LabelSelectorAsSelector(pp.Spec.Selector)
	if err != nil {
		return nil, fmt.Errorf("spec.selector: %w", err)
	}
	source, err := yaml.YAMLToJSON(doc)
	if err != nil {
		return nil, err
	}
	status, err := statusBlock(source, "spec", "patch")
	if err != nil {
		return nil, err
	}
	body := pp.Spec.Patch
	return &PodPatch{
		Patch: podpatch.Patch{
			Name:        pp.Metadata.Name,
			Annotations: body.Metadata.Annotations,
			Finalizers:  body.Metadata.Finalizers,
			Status:      status,
		},
		namespaces: pp.Spec.Namespaces,
		selector:   selector,
		status:     body.Status,
		source:     string(source),
	}, nil
}
