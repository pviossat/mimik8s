package nodepatch

import (
	"strings"

	corev1 "k8s.io/api/core/v1"
	kubeletapis "k8s.io/kubelet/pkg/apis"
)

// RestrictedLabel reports whether a node is not allowed to change the label on
// itself. It follows getForbiddenLabels of the NodeRestriction plugin.
func RestrictedLabel(key string) bool {
	ns, _, ok := strings.Cut(key, "/")
	if !ok {
		return false
	}
	in := func(domain string) bool { return ns == domain || strings.HasSuffix(ns, "."+domain) }
	if in(corev1.LabelNamespaceNodeRestriction) {
		return true
	}
	return (in("kubernetes.io") || in("k8s.io")) && !kubeletapis.IsKubeletLabel(key)
}
