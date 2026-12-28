package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const MirrorPodKind = "MirrorPod"

// MirrorPod describes a mirror pod that mimik8s creates on the emulated node.
//
// The types hold only what a node may set on a mirror pod. A mirror pod cannot
// refer to another API object: no service account, Secret, ConfigMap,
// PersistentVolumeClaim or ResourceClaim. The fields keep the names and the
// types of the core Pod, so that the JSON of a template is that of a Pod.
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
	Spec     MirrorPodTemplateSpec `json:"spec"`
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

// MirrorPodTemplateSpec is a core PodSpec without:
//   - nodeName, which mimik8s sets
//   - serviceAccountName, serviceAccount, automountServiceAccountToken,
//     imagePullSecrets and resourceClaims, as they refer to API objects
//   - ephemeralContainers and schedulingGates, which the API server rejects on
//     a pod created with a node name
//   - priority, preemptionPolicy and overhead, which admission computes from
//     priorityClassName and runtimeClassName
type MirrorPodTemplateSpec struct {
	InitContainers []MirrorPodContainer `json:"initContainers,omitempty"`
	Containers     []MirrorPodContainer `json:"containers"`
	Volumes        []MirrorPodVolume    `json:"volumes,omitempty"`

	RestartPolicy                 corev1.RestartPolicy      `json:"restartPolicy,omitempty"`
	TerminationGracePeriodSeconds *int64                    `json:"terminationGracePeriodSeconds,omitempty"`
	ActiveDeadlineSeconds         *int64                    `json:"activeDeadlineSeconds,omitempty"`
	ReadinessGates                []corev1.PodReadinessGate `json:"readinessGates,omitempty"`

	// PriorityClassName and RuntimeClassName must exist in the cluster.
	PriorityClassName string  `json:"priorityClassName,omitempty"`
	RuntimeClassName  *string `json:"runtimeClassName,omitempty"`

	// The pod is already bound to the node, so these fields do not affect its
	// placement. However, the scheduler uses its anti-affinity when it places other
	// pods, and a NoExecute taint evicts the pod if it does not tolerate the taint.
	NodeSelector              map[string]string                 `json:"nodeSelector,omitempty"`
	Affinity                  *corev1.Affinity                  `json:"affinity,omitempty"`
	Tolerations               []corev1.Toleration               `json:"tolerations,omitempty"`
	TopologySpreadConstraints []corev1.TopologySpreadConstraint `json:"topologySpreadConstraints,omitempty"`
	SchedulerName             string                            `json:"schedulerName,omitempty"`

	HostNetwork           bool                       `json:"hostNetwork,omitempty"`
	HostPID               bool                       `json:"hostPID,omitempty"`
	HostIPC               bool                       `json:"hostIPC,omitempty"`
	HostUsers             *bool                      `json:"hostUsers,omitempty"`
	ShareProcessNamespace *bool                      `json:"shareProcessNamespace,omitempty"`
	SecurityContext       *corev1.PodSecurityContext `json:"securityContext,omitempty"`
	OS                    *corev1.PodOS              `json:"os,omitempty"`

	Hostname           string               `json:"hostname,omitempty"`
	Subdomain          string               `json:"subdomain,omitempty"`
	SetHostnameAsFQDN  *bool                `json:"setHostnameAsFQDN,omitempty"`
	HostAliases        []corev1.HostAlias   `json:"hostAliases,omitempty"`
	DNSPolicy          corev1.DNSPolicy     `json:"dnsPolicy,omitempty"`
	DNSConfig          *corev1.PodDNSConfig `json:"dnsConfig,omitempty"`
	EnableServiceLinks *bool                `json:"enableServiceLinks,omitempty"`
}

// MirrorPodContainer is a core Container without envFrom, which only reads
// Secrets and ConfigMaps, and without volumeDevices, which requires a
// PersistentVolumeClaim.
type MirrorPodContainer struct {
	Name       string                 `json:"name"`
	Image      string                 `json:"image,omitempty"`
	Command    []string               `json:"command,omitempty"`
	Args       []string               `json:"args,omitempty"`
	WorkingDir string                 `json:"workingDir,omitempty"`
	Ports      []corev1.ContainerPort `json:"ports,omitempty"`
	Env        []MirrorPodEnvVar      `json:"env,omitempty"`

	Resources    MirrorPodResources             `json:"resources,omitempty"`
	ResizePolicy []corev1.ContainerResizePolicy `json:"resizePolicy,omitempty"`
	// RestartPolicy Always makes an init container a sidecar. Older clusters reject
	// it on the other containers.
	RestartPolicy *corev1.ContainerRestartPolicy `json:"restartPolicy,omitempty"`
	VolumeMounts  []corev1.VolumeMount           `json:"volumeMounts,omitempty"`

	LivenessProbe  *corev1.Probe     `json:"livenessProbe,omitempty"`
	ReadinessProbe *corev1.Probe     `json:"readinessProbe,omitempty"`
	StartupProbe   *corev1.Probe     `json:"startupProbe,omitempty"`
	Lifecycle      *corev1.Lifecycle `json:"lifecycle,omitempty"`

	TerminationMessagePath   string                          `json:"terminationMessagePath,omitempty"`
	TerminationMessagePolicy corev1.TerminationMessagePolicy `json:"terminationMessagePolicy,omitempty"`
	ImagePullPolicy          corev1.PullPolicy               `json:"imagePullPolicy,omitempty"`
	SecurityContext          *corev1.SecurityContext         `json:"securityContext,omitempty"`

	Stdin     bool `json:"stdin,omitempty"`
	StdinOnce bool `json:"stdinOnce,omitempty"`
	TTY       bool `json:"tty,omitempty"`
}

type MirrorPodEnvVar struct {
	Name      string                 `json:"name"`
	Value     string                 `json:"value,omitempty"`
	ValueFrom *MirrorPodEnvVarSource `json:"valueFrom,omitempty"`
}

type MirrorPodEnvVarSource struct {
	FieldRef         *corev1.ObjectFieldSelector   `json:"fieldRef,omitempty"`
	ResourceFieldRef *corev1.ResourceFieldSelector `json:"resourceFieldRef,omitempty"`
}

// MirrorPodResources has no claims, as a mirror pod has no resourceClaims.
type MirrorPodResources struct {
	Limits   corev1.ResourceList `json:"limits,omitempty"`
	Requests corev1.ResourceList `json:"requests,omitempty"`
}

// MirrorPodVolume holds the volume sources that do not refer to an API object.
// It omits iscsi and the deprecated in-tree drivers, although the API server
// accepts them.
type MirrorPodVolume struct {
	Name        string                          `json:"name"`
	EmptyDir    *corev1.EmptyDirVolumeSource    `json:"emptyDir,omitempty"`
	HostPath    *corev1.HostPathVolumeSource    `json:"hostPath,omitempty"`
	DownwardAPI *corev1.DownwardAPIVolumeSource `json:"downwardAPI,omitempty"`
	Projected   *MirrorPodProjectedVolumeSource `json:"projected,omitempty"`
	NFS         *corev1.NFSVolumeSource         `json:"nfs,omitempty"`
	FC          *corev1.FCVolumeSource          `json:"fc,omitempty"`
	// Image requires the ImageVolume feature gate on older clusters.
	Image *corev1.ImageVolumeSource `json:"image,omitempty"`
}

type MirrorPodProjectedVolumeSource struct {
	Sources     []MirrorPodVolumeProjection `json:"sources"`
	DefaultMode *int32                      `json:"defaultMode,omitempty"`
}

type MirrorPodVolumeProjection struct {
	DownwardAPI *corev1.DownwardAPIProjection `json:"downwardAPI,omitempty"`
}
