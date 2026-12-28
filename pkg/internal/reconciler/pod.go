package reconciler

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/strategicpatch"
	"k8s.io/klog/v2"

	"github.com/pviossat/mimik8s/pkg/internal/annotations"
	"github.com/pviossat/mimik8s/pkg/internal/applied"
	"github.com/pviossat/mimik8s/pkg/internal/manifests"
	"github.com/pviossat/mimik8s/pkg/internal/podpatch"
)

func podKey(pod *corev1.Pod) string { return manifests.PodKey(pod.Namespace, pod.Name) }

// syncPod converges one pod. A pod that mimik8s owns follows its MirrorPod: it
// is created, recreated and deleted with it. Any other pod is kept Running,
// with the in-place changes of its MirrorPod or, if it has none, of the
// matching PodPatches. As a kubelet does, syncPod confirms the graceful
// deletion of any pod.
func (r *Reconciler) syncPod(ctx context.Context, key string) error {
	ns, name := manifests.SplitPodKey(key)
	live, err := r.pods.Pods(ns).Get(name)
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("read the cache: %w", err)
	}
	exists := err == nil

	m := r.state.Load()
	dp := m.Desired[key]
	// unwanted is true for an owned pod that has no manifest or that must be
	// recreated.
	unwanted := exists && podpatch.IsOwned(live) && (dp == nil || r.outdated(live, dp))
	switch {
	case !exists && dp == nil:
		klog.V(4).Infof("Pod %s is gone and no manifest describes it", key)
		return nil
	case !exists:
		klog.V(4).Infof("Pod %s is missing, creating it", key)
		return r.createMirrorPod(ctx, dp)
	case unwanted && (!deletionConfirmed(live) || slices.Contains(live.Finalizers, podpatch.PreventDeletion)):
		if dp == nil {
			klog.V(4).Infof("Pod %s has no manifest any more, deleting it", key)
		} else {
			klog.V(4).Infof("Pod %s is outdated, recreating it", key)
		}
		held, err := r.deleteOwnedPod(ctx, live)
		if held {
			r.holdTerminating(live)
		}
		if err != nil || held || dp == nil {
			return err
		}
		return r.createMirrorPod(ctx, dp)
	case live.DeletionTimestamp != nil && !deletionConfirmed(live):
		// Another actor deleted the pod gracefully. The API server waits for the
		// kubelet to confirm the deletion.
		klog.V(4).Infof("Pod %s is Terminating, confirming its deletion", key)
		if _, err := r.deletePod(ctx, live); err != nil {
			return err
		}
		if dp != nil {
			r.holdTerminating(live) // the delete event triggers its recreation
		}
		return nil
	case dp == nil && unwanted:
		r.holdTerminating(live)
		klog.V(4).Infof("Pod %s is deleted, still held by finalizers %v", key, live.Finalizers)
		return nil
	case dp == nil:
		return r.syncUnmanagedPod(ctx, live, m.MatchingPatches(live))
	default:
		return r.assertPod(ctx, live, dp.Patch)
	}
}

// holdTerminating records that the manifests are not fully applied until the
// pod is gone.
func (r *Reconciler) holdTerminating(live *corev1.Pod) {
	reason := "it is being deleted"
	if len(live.Finalizers) > 0 {
		reason = fmt.Sprintf("Terminating, held by finalizers %v", live.Finalizers)
	}
	r.progress.hold(podKey(live), reason)
}

// outdated reports whether an owned pod must be recreated, either because its
// spec or its labels changed, or because it belongs to a previous node of the
// same name.
func (r *Reconciler) outdated(live *corev1.Pod, dp *manifests.DesiredPod) bool {
	node := r.currentNode()
	return live.Annotations[annotations.Mirror] != dp.Hash ||
		!slices.ContainsFunc(live.OwnerReferences, func(o metav1.OwnerReference) bool { return o.UID == node.UID })
}

// syncUnmanagedPod syncs a pod on the node that mimik8s did not create and that
// has no manifest. It reports the pod Running, as a kubelet does when the
// containers have started, and reverts any phase that another actor sets.
func (r *Reconciler) syncUnmanagedPod(ctx context.Context, live *corev1.Pod, patches []*podpatch.Patch) error {
	changed := len(patches) > 0 || applied.Changed(live)
	if !changed && (live.DeletionTimestamp != nil || podpatch.IsRunning(live)) {
		klog.V(4).Infof("Pod %s has no manifest and needs no change", podKey(live))
		return nil
	}
	return r.assertPod(ctx, live, patches...)
}

func (r *Reconciler) createMirrorPod(ctx context.Context, dp *manifests.DesiredPod) error {
	body := podpatch.NewPod(dp.Pod, dp.Hash, nodeOwner(r.currentNode()))
	pods := r.cs.CoreV1().Pods(body.Namespace)

	live, err := pods.Create(ctx, body, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		// Either the cache is stale, or the pod is on another node. Get the live pod.
		if live, err = pods.Get(ctx, body.Name, metav1.GetOptions{}); err != nil {
			return fmt.Errorf("get existing pod: %w", err)
		}
		if live.Spec.NodeName != r.nodeName {
			return fmt.Errorf("create mirror pod: a pod with this name already exists on node %q", live.Spec.NodeName)
		}
	} else if err != nil {
		return fmt.Errorf("create mirror pod: %w", err)
	} else {
		klog.Infof("Mirror pod %s created", podKey(live))
	}
	return r.assertPod(ctx, live, dp.Patch)
}

// deleteOwnedPod deletes an owned pod that is no longer wanted. It first
// removes the PreventDeletion finalizer, which must block only the other
// actors. Any other finalizer still blocks the deletion.
func (r *Reconciler) deleteOwnedPod(ctx context.Context, live *corev1.Pod) (held bool, err error) {
	if slices.Contains(live.Finalizers, podpatch.PreventDeletion) {
		patch, err := podpatch.ReleaseBody()
		if err != nil {
			return false, err
		}
		live, err = r.cs.CoreV1().Pods(live.Namespace).Patch(ctx, live.Name, types.StrategicMergePatchType, patch, metav1.PatchOptions{}, "status")
		if apierrors.IsNotFound(err) {
			return false, nil
		} else if err != nil {
			return false, fmt.Errorf("remove the finalizer %s: %w", podpatch.PreventDeletion, err)
		}
	}
	return r.deletePod(ctx, live)
}

// deletePod deletes a pod with no grace period, as a kubelet does to confirm
// the termination. The UID precondition prevents the deletion of a new pod with
// the same name. held reports whether finalizers keep the pod Terminating. The
// pod is then released when another actor removes them, or when they are
// removed from the MirrorPod or the PodPatch.
func (r *Reconciler) deletePod(ctx context.Context, live *corev1.Pod) (held bool, err error) {
	grace := int64(0)
	err = r.cs.CoreV1().Pods(live.Namespace).Delete(ctx, live.Name, metav1.DeleteOptions{
		GracePeriodSeconds: &grace,
		Preconditions:      &metav1.Preconditions{UID: &live.UID},
	})
	if apierrors.IsNotFound(err) || apierrors.IsConflict(err) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("delete pod: %w", err)
	}
	if len(live.Finalizers) > 0 {
		klog.Infof("Pod %s deleted, held Terminating by finalizers %v until they are removed", podKey(live), live.Finalizers)
		return true, nil
	}
	klog.Infof("Pod %s deleted", podKey(live))
	return false, nil
}

// deletionConfirmed reports whether the pod is deleted with a grace period of
// zero, so that only its finalizers block the deletion.
func deletionConfirmed(pod *corev1.Pod) bool {
	g := pod.DeletionGracePeriodSeconds
	return pod.DeletionTimestamp != nil && g != nil && *g == 0
}

// assertPod reports the pod as Running, with the changes of the patches. If a
// terminated container of an owned pod cannot restart, assertPod recreates the
// pod.
func (r *Reconciler) assertPod(ctx context.Context, live *corev1.Pod, patches ...*podpatch.Patch) error {
	live, stuck, err := r.patchPod(ctx, live, patches)
	switch {
	case err != nil || !stuck:
		return err
	case !podpatch.IsOwned(live):
		r.warnOnce(fmt.Sprintf("pod %s has a terminated container that its restart policy does not let run again: delete the pod to get a running one", podKey(live)))
		return nil
	case live.DeletionTimestamp != nil:
		return nil
	}
	// A terminated container can run again only in a new pod. The delete event
	// triggers its creation.
	klog.Infof("Pod %s has a terminated container that cannot restart, recreating", podKey(live))
	r.progress.hold(podKey(live), "recreating it, as a terminated container cannot restart")
	_, err = r.deleteOwnedPod(ctx, live)
	return err
}

// patchPod applies the Running status and the patches to the pod, and undoes
// the former patches. It sends no request if the pod is already in sync. after
// is the resulting pod. stuck reports whether a container cannot leave its
// terminated state.
func (r *Reconciler) patchPod(ctx context.Context, live *corev1.Pod, patches []*podpatch.Patch) (after *corev1.Pod, stuck bool, err error) {
	if podpatch.RecordLost(live) {
		r.warnLostRecord("pod " + podKey(live))
	}
	// Reuse the existing start time, so that repeated syncs do not change the
	// timestamps.
	start := metav1.Now().Rfc3339Copy()
	if live.Status.StartTime != nil {
		start = *live.Status.StartTime
	}
	st, unknown, err := podpatch.Build(live, start, podpatch.Overlays(patches)...)
	if err != nil {
		return live, false, fmt.Errorf("merge the status: %w", err)
	}
	for _, c := range unknown {
		if podpatch.IsOwned(live) {
			break // already reported when the MirrorPod was loaded
		}
		r.warnOnce(fmt.Sprintf("pod %s has no container %q, its status is skipped", podKey(live), c))
	}
	st, stuck = podpatch.KeepTerminated(live, st)

	data, err := podpatch.PatchBody(live, patches, st)
	if err != nil {
		return live, stuck, fmt.Errorf("compute the status patch: %w", err)
	}
	if same, err := isNoop(live, data); err != nil {
		return live, stuck, err
	} else if same {
		klog.V(4).Infof("Pod %s in sync", podKey(live))
		return live, stuck, nil
	}
	after, err = r.cs.CoreV1().Pods(live.Namespace).Patch(ctx, live.Name, types.StrategicMergePatchType, data, metav1.PatchOptions{}, "status")
	if apierrors.IsNotFound(err) {
		// The delete event queues the pod again.
		return live, false, nil
	} else if err != nil {
		return live, stuck, fmt.Errorf("patch the status of pod %s: %w", podKey(live), err)
	}

	logPatched(live, st, patches)
	return after, stuck, nil
}

func logPatched(live *corev1.Pod, st corev1.PodStatus, patches []*podpatch.Patch) {
	becameRunning := st.Phase == corev1.PodRunning && live.Status.Phase != corev1.PodRunning
	switch {
	case len(patches) > 0 && patches[0].Name == "" && !becameRunning:
		klog.Infof("Pod %s patched by its MirrorPod", podKey(live))
	case len(patches) > 0 && patches[0].Name != "":
		names := make([]string, len(patches))
		for i, p := range patches {
			names[i] = p.Name
		}
		klog.Infof("Pod %s patched by PodPatch %s", podKey(live), strings.Join(names, ", "))
	case len(patches) == 0 && podpatch.IsPatched(live):
		klog.Infof("Pod %s: patch undone", podKey(live))
	case becameRunning:
		klog.Infof("Pod %s reported Running", podKey(live))
	}
}

// isNoop reports whether the strategic merge patch changes nothing. This check
// avoids requests for objects in sync, and prevents a loop in which mimik8s
// reacts to its own writes.
func isNoop[T any](live *T, patch []byte) (bool, error) {
	raw, err := json.Marshal(live)
	if err != nil {
		return false, err
	}
	var got T
	merged, err := strategicpatch.StrategicMergePatch(raw, patch, got)
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(merged, &got); err != nil {
		return false, err
	}
	return equality.Semantic.DeepEqual(live, &got), nil
}
