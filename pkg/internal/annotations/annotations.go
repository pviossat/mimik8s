// Package annotations holds the annotation keys that mimik8s sets or reserves.
package annotations

import (
	"strings"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	Mirror = corev1.MirrorPodAnnotationKey
	Source = "kubernetes.io/config.source"
	Hash   = "kubernetes.io/config.hash"

	// Managed marks the objects that mimik8s created or changed. Its value is Owned
	// or Adopted.
	Managed = "mimik8s.sh/managed"

	// Applied records the changes that mimik8s made to an object, with the previous
	// values, so that it can restore them, even after a crash. The mirror pods that
	// mimik8s owns do not have this annotation, because mimik8s deletes them. The
	// Lease does not have it either.
	Applied = "mimik8s.sh/applied"
)

const (
	// Owned marks an object that mimik8s created, and that it deletes when it
	// stops. A node that mimik8s created is cordoned and drained, not deleted.
	Owned = "owned"
	// Adopted marks an object that already existed, and that mimik8s restores when
	// it stops.
	Adopted = "adopted"
)

// SetOwned marks an object that mimik8s is about to create.
func SetOwned(meta *metav1.ObjectMeta) { metav1.SetMetaDataAnnotation(meta, Managed, Owned) }

func IsOwned(obj metav1.Object) bool { return obj.GetAnnotations()[Managed] == Owned }

func IsAdopted(obj metav1.Object) bool { return obj.GetAnnotations()[Managed] == Adopted }

// Reserved reports whether an annotation is one that the API server does not
// let a node change, or one that mimik8s sets itself.
func Reserved(key string) bool {
	return key == Mirror || key == Hash || key == Source ||
		strings.HasPrefix(key, "mimik8s.sh/") ||
		strings.HasPrefix(key, corev1.DeprecatedAppArmorBetaContainerAnnotationKeyPrefix)
}
