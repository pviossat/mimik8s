package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const EmulatedNodeKind = "EmulatedNode"

// EmulatedNode describes the node mimik8s emulates.
type EmulatedNode struct {
	metav1.TypeMeta `json:",inline"`
	Metadata        EmulatedNodeMeta `json:"metadata"`
	Spec            EmulatedNodeSpec `json:"spec"`
}

type EmulatedNodeMeta struct {
	Name string `json:"name"`
}

type EmulatedNodeSpec struct {
	// Usage is the resource usage that the metrics endpoint serves for the node. It
	// defaults to the allocatable resources, then to the capacity.
	Usage    Usage        `json:"usage"`
	Template NodeTemplate `json:"template"`
}

type NodeTemplate struct {
	Metadata NodeTemplateMeta  `json:"metadata"`
	Spec     NodeTemplateSpec  `json:"spec"`
	Status   corev1.NodeStatus `json:"status"`
}

type NodeTemplateMeta struct {
	// Labels that NodeRestriction denies are dropped when mimik8s runs as the node.
	Labels      map[string]string `json:"labels"`
	Annotations map[string]string `json:"annotations"`
	Finalizers  []string          `json:"finalizers"`
}

type NodeTemplateSpec struct {
	// Taints are applied only when the node is created: a node cannot change its
	// own taints.
	Taints []corev1.Taint `json:"taints"`
	// If Unschedulable is not set, the value on the node is left unchanged, so that
	// mimik8s does not undo a kubectl cordon.
	Unschedulable *bool `json:"unschedulable"`
	// ProviderID and PodCIDRs can be set only once: the API server rejects a
	// change.
	ProviderID string   `json:"providerID"`
	PodCIDRs   []string `json:"podCIDRs"`
}
