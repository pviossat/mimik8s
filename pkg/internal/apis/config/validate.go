// Package config decodes and validates the mimik8s configuration kinds.
package config

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/pviossat/mimik8s/pkg/apis/config/v1alpha1"
	"github.com/pviossat/mimik8s/pkg/internal/annotations"
)

// The validate functions reject values that the Go types allow, but that a node
// cannot set or that the API server always rejects.

func validateEmulatedNode(en *v1alpha1.EmulatedNode) (issues Issues) {
	issues.name("metadata.name", en.Metadata.Name, validation.IsDNS1123Subdomain)
	issues.usage("spec.usage", en.Spec.Usage)
	issues.labels("spec.template.metadata.labels", en.Spec.Template.Metadata.Labels)
	issues.annotations("spec.template.metadata.annotations", en.Spec.Template.Metadata.Annotations)
	if en.Spec.Template.Spec.ConfigSource != nil { //nolint:staticcheck // deprecated, but still a field of the type
		issues.add("spec.template.spec.configSource", "cannot be set by a node")
	}
	seen := map[corev1.NodeConditionType]bool{}
	for i, c := range en.Spec.Template.Status.Conditions {
		path := fmt.Sprintf("spec.template.status.conditions[%d]", i)
		switch {
		case c.Type == "" || c.Status == "":
			issues.add(path, "type and status are required")
		case seen[c.Type]:
			issues.add(path, "duplicate type %s", c.Type)
		}
		seen[c.Type] = true
	}
	return issues
}

func validatePodPatch(pp *v1alpha1.PodPatch) (issues Issues) {
	if pp.Metadata.Name == "" {
		issues.add("metadata.name", "is required")
	}
	if pp.Spec.Selector == nil {
		issues.add("spec.selector", "is required, use {} to match every pod")
	} else if _, err := metav1.LabelSelectorAsSelector(pp.Spec.Selector); err != nil {
		issues.add("spec.selector", "%v", err)
	}
	issues.podChanges("spec.patch", pp.Spec.Patch.Metadata.Annotations, pp.Spec.Patch.Status)
	return issues
}

func validateMirrorPod(mp *v1alpha1.MirrorPod) (issues Issues) {
	t := mp.Spec.Template
	issues.name("metadata.name", mp.Metadata.Name, validation.IsDNS1123Subdomain)
	if mp.Metadata.Namespace != "" {
		issues.name("metadata.namespace", mp.Metadata.Namespace, validation.IsDNS1123Label)
	}
	issues.labels("spec.template.metadata.labels", t.Metadata.Labels)
	if len(t.Spec.Containers) == 0 {
		issues.add("spec.template.spec.containers", "is required")
	}
	seen := map[string]bool{}
	containers := func(path string, list []corev1.Container) {
		for i, c := range list {
			at := fmt.Sprintf("%s[%d]", path, i)
			issues.name(at+".name", c.Name, validation.IsDNS1123Label)
			if c.Name != "" && seen[c.Name] {
				issues.add(at+".name", "duplicate name %s", c.Name)
			}
			seen[c.Name] = true
			if c.Image == "" {
				issues.add(at+".image", "is required")
			}
		}
	}
	containers("spec.template.spec.initContainers", t.Spec.InitContainers)
	containers("spec.template.spec.containers", t.Spec.Containers)
	issues.mirrorPodSpec("spec.template.spec", t.Spec)
	if len(t.Status.EphemeralContainerStatuses) > 0 {
		issues.add("spec.template.status.ephemeralContainerStatuses", "a mirror pod has no ephemeral container")
	}
	issues.podChanges("spec.template", t.Metadata.Annotations, t.Status)
	return issues
}

func validatePodMetrics(pm *v1alpha1.PodMetrics) (issues Issues) {
	if pm.Metadata.Name == "" {
		issues.add("metadata.name", "is required")
	}
	if len(pm.Spec.Containers) == 0 {
		issues.add("spec.containers", "is required")
	}
	seen := map[string]bool{}
	for i, c := range pm.Spec.Containers {
		path := fmt.Sprintf("spec.containers[%d]", i)
		switch {
		case c.Name == "":
			issues.add(path+".name", "is required")
		case seen[c.Name]:
			issues.add(path+".name", "duplicate name %s", c.Name)
		}
		seen[c.Name] = true
		issues.usage(path+".usage", c.Usage)
	}
	return issues
}

func (issues *Issues) name(path, name string, check func(string) []string) {
	if name == "" {
		issues.add(path, "is required")
	} else if errs := check(name); len(errs) > 0 {
		issues.add(path, "invalid name %q: %s", name, strings.Join(errs, ", "))
	}
}

func (issues *Issues) labels(path string, labels map[string]string) {
	for _, key := range slices.Sorted(maps.Keys(labels)) {
		if errs := validation.IsQualifiedName(key); len(errs) > 0 {
			issues.add(join(path, key), "invalid label name: %s", strings.Join(errs, ", "))
		}
		if errs := validation.IsValidLabelValue(labels[key]); len(errs) > 0 {
			issues.add(join(path, key), "invalid label value %q: %s", labels[key], strings.Join(errs, ", "))
		}
	}
}

func (issues *Issues) annotations(path string, annots map[string]string) {
	for _, key := range slices.Sorted(maps.Keys(annots)) {
		if annotations.Reserved(key) {
			issues.add(join(path, key), "cannot be set")
		}
	}
}

func (issues *Issues) usage(path string, u v1alpha1.Usage) {
	if u.CPU != nil && u.CPU.Sign() < 0 {
		issues.add(path+".cpu", "cannot be negative")
	}
	if u.Memory != nil && u.Memory.Sign() < 0 {
		issues.add(path+".memory", "cannot be negative")
	}
}

// podChanges validates the fields that are sent to pods/status. path is the
// path of the block that contains the metadata and the status.
func (issues *Issues) podChanges(path string, annots map[string]string, st corev1.PodStatus) {
	issues.annotations(path+".metadata.annotations", annots)
	if st.QOSClass != "" {
		issues.add(path+".status.qosClass", "is immutable")
	}
	if len(st.ResourceClaimStatuses) > 0 {
		issues.add(path+".status.resourceClaimStatuses", "cannot be set by a node")
	}
	// The type and the name are the keys by which these lists merge. The other
	// fields can be omitted, to keep their value.
	seen := map[corev1.PodConditionType]bool{}
	for i, c := range st.Conditions {
		at := fmt.Sprintf("%s.status.conditions[%d].type", path, i)
		switch {
		case c.Type == "":
			issues.add(at, "is required")
		case seen[c.Type]:
			issues.add(at, "duplicate type %s", c.Type)
		}
		seen[c.Type] = true
	}
	for _, l := range []struct {
		field    string
		statuses []corev1.ContainerStatus
	}{
		{"initContainerStatuses", st.InitContainerStatuses},
		{"containerStatuses", st.ContainerStatuses},
		{"ephemeralContainerStatuses", st.EphemeralContainerStatuses},
	} {
		for i, c := range l.statuses {
			if c.Name == "" {
				issues.add(fmt.Sprintf("%s.status.%s[%d].name", path, l.field, i), "is required")
			}
		}
	}
	if st.PodIP != "" && len(st.PodIPs) > 0 && st.PodIPs[0].IP != st.PodIP {
		issues.add(path+".status.podIPs[0]", "must equal podIP")
	}
	if st.HostIP != "" && len(st.HostIPs) > 0 && st.HostIPs[0].IP != st.HostIP {
		issues.add(path+".status.hostIPs[0]", "must equal hostIP")
	}
}
