package v1alpha1

import "k8s.io/apimachinery/pkg/api/resource"

const APIVersion = "mimik8s.sh/v1alpha1"

// Usage holds the resource usage. A nil field falls back to a default.
type Usage struct {
	CPU    *resource.Quantity `json:"cpu,omitempty"`
	Memory *resource.Quantity `json:"memory,omitempty"`
}
