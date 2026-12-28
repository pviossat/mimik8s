package podpatch

import (
	"encoding/json"
	"maps"
	"slices"

	corev1 "k8s.io/api/core/v1"

	"github.com/pviossat/mimik8s/pkg/internal/annotations"
	"github.com/pviossat/mimik8s/pkg/internal/applied"
	"github.com/pviossat/mimik8s/pkg/internal/jsonutil"
)

// podRecord holds the changes that mimik8s made to a pod. Each entry holds the
// value to restore, or null if the entry must be removed.
type podRecord struct {
	Annotations map[string]*string `json:"annotations,omitempty"`
	Finalizers  []string           `json:"finalizers,omitempty"`
	// Status holds the status fields, except the conditions. Conditions holds the
	// conditions by type.
	Status     map[string]any `json:"status,omitempty"`
	Conditions map[string]any `json:"conditions,omitempty"`
}

const conditionsField = "conditions"

// conditionFields are the optional fields of a pod condition.
var conditionFields = []string{"reason", "message", "lastProbeTime", "lastTransitionTime", "observedGeneration"}

// runningFields are the fields that the Running status sets, in addition to the
// conditions.
var runningFields = []string{"phase", "startTime", "containerStatuses"}

// IsOwned reports whether mimik8s created the pod. An owned pod follows its
// manifest. Any other pod on the node, including the mirror pods of other
// actors, is only kept Running. The mirror annotation is also required, because
// the API server makes it immutable: a pod that only copies the managed
// annotation is not owned.
func IsOwned(pod *corev1.Pod) bool {
	_, mirror := pod.Annotations[annotations.Mirror]
	return mirror && annotations.IsOwned(pod)
}

func RecordLost(pod *corev1.Pod) bool { return applied.Lost[podRecord](pod) }

// IsPatched reports whether the record of a pod contains changes other than the
// Running status.
func IsPatched(pod *corev1.Pod) bool {
	rec := applied.Read[podRecord](pod)
	for field := range rec.Status {
		if !slices.Contains(runningFields, field) {
			return true
		}
	}
	for t := range rec.Conditions {
		if !slices.Contains(defaultConditions, corev1.PodConditionType(t)) {
			return true
		}
	}
	return len(rec.Annotations)+len(rec.Finalizers) > 0
}

// everythingOn returns a record for a pod that mimik8s owns. It marks for
// removal everything that the MirrorPod does not declare, as if mimik8s had set
// it.
func everythingOn(live *corev1.Pod) podRecord {
	rec := podRecord{
		Annotations: map[string]*string{},
		Finalizers:  live.Finalizers,
		Status:      map[string]any{},
		Conditions:  map[string]any{},
	}
	for k := range live.Annotations {
		rec.Annotations[k] = nil
	}
	for _, field := range clearedFields {
		rec.Status[field] = nil
	}
	for _, c := range live.Status.Conditions {
		rec.Conditions[string(c.Type)] = nil
	}
	return rec
}

// PatchBody returns the body to send to pods/status. It contains the status,
// the metadata of the patches, and the previous values of the fields that
// former patches changed and that the current patches do not.
//
// A pod that mimik8s owns has no record: everything that its MirrorPod does not
// declare is removed, regardless of which actor set it.
func PatchBody(live *corev1.Pod, patches []*Patch, st corev1.PodStatus) ([]byte, error) {
	wanted, err := OverlayFromStatus(st)
	if err != nil {
		return nil, err
	}
	want := map[string]string{}
	var finalizers []string
	for _, p := range patches {
		maps.Copy(want, p.Annotations)
		finalizers = append(finalizers, p.Finalizers...)
	}

	if IsOwned(live) {
		body, _, err := podBody(live, want, finalizers, wanted, everythingOn(live))
		if err != nil {
			return nil, err
		}
		return body.marshal(live, podRecord{})
	}
	body, rec, err := podBody(live, want, finalizers, wanted, applied.Read[podRecord](live))
	if err != nil {
		return nil, err
	}
	if !annotations.IsAdopted(live) {
		body.annotations[annotations.Managed] = annotations.Adopted
	}
	return body.marshal(live, rec)
}

// RestoreBody returns the body to send to pods/status to undo all the changes
// that mimik8s made to a pod that it does not own.
func RestoreBody(live *corev1.Pod) ([]byte, error) {
	body, rec, err := podBody(live, nil, nil, nil, applied.Read[podRecord](live))
	if err != nil {
		return nil, err
	}
	if _, ok := live.Annotations[annotations.Managed]; ok {
		body.annotations[annotations.Managed] = nil
	}
	return body.marshal(live, rec)
}

// podChanges is a strategic merge patch for pods/status. A node cannot patch a pod, but
// pods/status also persists changes to its annotations and finalizers. The API server
// denies label changes there, and ignores the spec and the owner references.
type podChanges struct {
	annotations map[string]any
	add, remove []string // finalizers
	status      map[string]any
}

// marshal returns the patch as JSON. The patch also replaces the record of the
// live pod with rec.
func (c podChanges) marshal(live *corev1.Pod, rec podRecord) ([]byte, error) {
	if err := applied.Set(c.annotations, live, rec); err != nil {
		return nil, err
	}
	body := map[string]any{"status": c.status}
	if meta := applied.MetaPatch(nil, c.annotations, c.add, c.remove); len(meta) > 0 {
		body["metadata"] = meta
	}
	return json.Marshal(body)
}

// podBody returns the changes that convert the live pod to the wanted state,
// and the new record. Fields that are no longer wanted get their previous
// values from old.
func podBody(live *corev1.Pod, annots map[string]string, finalizers []string, wanted Overlay, old podRecord) (c podChanges, rec podRecord, err error) {
	current, err := OverlayFromStatus(live.Status)
	if err != nil {
		return c, rec, err
	}
	c.annotations, rec.Annotations = applied.MapChanges(live.Annotations, annots, old.Annotations)
	c.add, c.remove, rec.Finalizers = applied.FinalizerChanges(live, applied.SortedSet(finalizers), old.Finalizers)

	fields := maps.Clone(map[string]any(wanted))
	delete(fields, conditionsField)
	rec.Status = applied.Previous(fields, old.Status, current)
	previous := map[string]any{}
	for field, prev := range old.Status {
		if _, ok := fields[field]; !ok && field != conditionsField {
			previous[field] = prev
		}
	}
	if err := keepTerminatedFields(live, previous); err != nil {
		return c, rec, err
	}
	c.status = maps.Clone(previous)
	maps.Copy(c.status, fields)
	replaceIPs(c.status, current)

	rec.Conditions = applied.Previous(jsonutil.ByType(wanted[conditionsField]), old.Conditions, jsonutil.ByType(current[conditionsField]))
	if list := applied.ConditionChanges(jsonutil.Objects(wanted[conditionsField]), old.Conditions, conditionFields); len(list) > 0 {
		c.status[conditionsField] = list
	}
	return c, rec, nil
}
