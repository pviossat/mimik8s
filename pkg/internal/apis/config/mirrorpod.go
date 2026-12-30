package config

import (
	"fmt"

	corev1 "k8s.io/api/core/v1"
)

// mirrorPodSpec rejects what the API server always refuses in the spec of a mirror
// pod that a node creates. It follows HasAPIObjectReference and ValidatePodCreate
// of Kubernetes, and the ServiceAccount and RuntimeClass admission plugins. As
// they do, it accepts an empty list and a reference without a name.
//
// The values that depend on the cluster, such as a priority that must match the
// priority class, are left to the API server.
func (issues *Issues) mirrorPodSpec(path string, spec corev1.PodSpec) {
	if spec.ServiceAccountName != "" {
		issues.add(path+".serviceAccountName", "a mirror pod cannot have a service account")
	}
	if spec.DeprecatedServiceAccount != "" {
		issues.add(path+".serviceAccount", "a mirror pod cannot have a service account")
	}
	for i, ref := range spec.ImagePullSecrets {
		issues.reference(fmt.Sprintf("%s.imagePullSecrets[%d]", path, i), "Secret", ref.Name)
	}
	if len(spec.ResourceClaims) > 0 {
		issues.add(path+".resourceClaims", "a mirror pod cannot refer to a ResourceClaim")
	}
	if len(spec.EphemeralContainers) > 0 {
		issues.add(path+".ephemeralContainers", "cannot be set when a pod is created")
	}
	if len(spec.SchedulingGates) > 0 {
		issues.add(path+".schedulingGates", "cannot be set on a pod that is bound to a node")
	}
	if len(spec.Overhead) > 0 && spec.RuntimeClassName == nil {
		issues.add(path+".overhead", "requires a runtimeClassName that defines it")
	}
	issues.containerReferences(path+".initContainers", spec.InitContainers)
	issues.containerReferences(path+".containers", spec.Containers)
	for i, v := range spec.Volumes {
		issues.volumeReferences(fmt.Sprintf("%s.volumes[%d]", path, i), v.VolumeSource)
	}
}

func (issues *Issues) reference(path, kind, name string) {
	if name != "" {
		issues.add(path, "a mirror pod cannot refer to a %s", kind)
	}
}

func (issues *Issues) containerReferences(path string, containers []corev1.Container) {
	for i, c := range containers {
		for j, e := range c.EnvFrom {
			at := fmt.Sprintf("%s[%d].envFrom[%d]", path, i, j)
			if e.SecretRef != nil {
				issues.reference(at+".secretRef", "Secret", e.SecretRef.Name)
			}
			if e.ConfigMapRef != nil {
				issues.reference(at+".configMapRef", "ConfigMap", e.ConfigMapRef.Name)
			}
		}
		for j, e := range c.Env {
			if e.ValueFrom == nil {
				continue
			}
			at := fmt.Sprintf("%s[%d].env[%d].valueFrom", path, i, j)
			if ref := e.ValueFrom.SecretKeyRef; ref != nil {
				issues.reference(at+".secretKeyRef", "Secret", ref.Name)
			}
			if ref := e.ValueFrom.ConfigMapKeyRef; ref != nil {
				issues.reference(at+".configMapKeyRef", "ConfigMap", ref.Name)
			}
		}
	}
}

func (issues *Issues) volumeReferences(path string, v corev1.VolumeSource) {
	for _, s := range []struct {
		field string
		set   bool
		kind  string
	}{
		{"configMap", v.ConfigMap != nil, "ConfigMap"},
		{"secret", v.Secret != nil, "Secret"},
		{"csi", v.CSI != nil, "CSIDriver"},
		{"glusterfs", v.Glusterfs != nil, "Endpoints"},
		{"persistentVolumeClaim", v.PersistentVolumeClaim != nil, "PersistentVolumeClaim"},
		{"ephemeral", v.Ephemeral != nil, "PersistentVolumeClaim"},
		{"azureFile", v.AzureFile != nil, "Secret"},
	} {
		if s.set {
			issues.add(path+"."+s.field, "a mirror pod cannot refer to a %s: use an emptyDir or a hostPath", s.kind)
		}
	}

	if v.CephFS != nil && v.CephFS.SecretRef != nil {
		issues.reference(path+".cephfs.secretRef", "Secret", v.CephFS.SecretRef.Name)
	}
	if v.Cinder != nil && v.Cinder.SecretRef != nil {
		issues.reference(path+".cinder.secretRef", "Secret", v.Cinder.SecretRef.Name)
	}
	if v.FlexVolume != nil && v.FlexVolume.SecretRef != nil {
		issues.reference(path+".flexVolume.secretRef", "Secret", v.FlexVolume.SecretRef.Name)
	}
	if v.RBD != nil && v.RBD.SecretRef != nil {
		issues.reference(path+".rbd.secretRef", "Secret", v.RBD.SecretRef.Name)
	}
	if v.ScaleIO != nil && v.ScaleIO.SecretRef != nil {
		issues.reference(path+".scaleIO.secretRef", "Secret", v.ScaleIO.SecretRef.Name)
	}
	if v.ISCSI != nil && v.ISCSI.SecretRef != nil {
		issues.reference(path+".iscsi.secretRef", "Secret", v.ISCSI.SecretRef.Name)
	}
	if v.StorageOS != nil && v.StorageOS.SecretRef != nil {
		issues.reference(path+".storageos.secretRef", "Secret", v.StorageOS.SecretRef.Name)
	}

	if v.Projected != nil {
		for i, s := range v.Projected.Sources {
			other := s
			other.DownwardAPI = nil
			if s.DownwardAPI == nil || other != (corev1.VolumeProjection{}) {
				issues.add(fmt.Sprintf("%s.projected.sources[%d]", path, i), "only downwardAPI can be projected in a mirror pod")
			}
		}
	}
}
