package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

const PodMetricsKind = "PodMetrics"

// PodMetrics declares the usage that the metrics endpoint serves for a pod. The
// pod may be on another node, or not exist.
type PodMetrics struct {
	metav1.TypeMeta `json:",inline"`
	Metadata        PodMetricsMeta `json:"metadata"`
	Spec            PodMetricsSpec `json:"spec"`
}

type PodMetricsMeta struct {
	Name string `json:"name"`
	// Namespace defaults to "default".
	Namespace string `json:"namespace,omitempty"`
}

type PodMetricsSpec struct {
	Containers []ContainerMetrics `json:"containers"`
}

type ContainerMetrics struct {
	Name  string `json:"name"`
	Usage Usage  `json:"usage"`
}
