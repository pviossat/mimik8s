package nodepatch

import (
	"encoding/json"

	corev1 "k8s.io/api/core/v1"

	"github.com/pviossat/mimik8s/pkg/internal/applied"
	"github.com/pviossat/mimik8s/pkg/internal/jsonutil"
)

const conditionsField = "conditions"

// conditionFields are the optional fields of a node condition.
var conditionFields = []string{"reason", "message", "lastHeartbeatTime", "lastTransitionTime"}

// keyedFields are the status fields whose entries are independent of each
// other.
var keyedFields = map[string]bool{"capacity": true, "allocatable": true, "nodeInfo": true}

// StatusBody returns the body to send to nodes/status. It contains the
// wanted status, the previous values of the recorded fields that are no longer
// wanted, and the new record. If want is empty, the patch restores all the
// recorded fields.
//
// The four default conditions are not recorded, because Kubernetes sets them to
// Unknown after the heartbeat stops.
func StatusBody(live *corev1.Node, want corev1.NodeStatus) ([]byte, error) {
	wanted, err := statusFields(want)
	if err != nil {
		return nil, err
	}
	current, err := statusFields(live.Status)
	if err != nil {
		return nil, err
	}
	rec := applied.Read[nodeRecord](live)
	var old statusRecord
	if rec.Status != nil {
		old = *rec.Status
	}
	next := statusRecord{Entries: map[string]map[string]any{}}
	status := map[string]any{}

	whole := map[string]any{}
	for field, v := range wanted {
		switch {
		case field == conditionsField:
		case keyedFields[field]:
			status[field] = v
			entries, _ := v.(map[string]any)
			before, _ := current[field].(map[string]any)
			next.Entries[field] = applied.Previous(entries, old.Entries[field], before)
		default:
			status[field], whole[field] = v, v
		}
	}
	next.Fields = applied.Previous(whole, old.Fields, current)

	for field, prev := range old.Fields {
		if _, ok := wanted[field]; !ok {
			status[field] = prev
		}
	}
	for field, entries := range old.Entries {
		if !keyedFields[field] {
			continue
		}
		out, _ := status[field].(map[string]any)
		if out == nil {
			out = map[string]any{}
		}
		for k, prev := range entries {
			if _, ok := out[k]; !ok {
				out[k] = prev
			}
		}
		status[field] = out
	}
	// Addresses merge by type, but a node can have several addresses of the same
	// type.
	if list, ok := status["addresses"].([]any); ok {
		status["addresses"] = append(list, map[string]any{"$patch": "replace"})
	}

	conditions, recorded := patchConditions(wanted, current, old.Entries[conditionsField])
	if len(conditions) > 0 {
		status[conditionsField] = conditions
	}
	if len(recorded) > 0 {
		next.Entries[conditionsField] = recorded
	}

	patch := map[string]any{"status": status}
	rec.Status = nil
	if len(next.Fields)+len(next.Entries) > 0 {
		rec.Status = &next
	}
	annots := map[string]any{}
	if err := applied.Set(annots, live, rec); err != nil {
		return nil, err
	}
	if len(annots) > 0 {
		patch["metadata"] = map[string]any{"annotations": annots}
	}
	return json.Marshal(patch)
}

// patchConditions returns the conditions to send, and the custom conditions to
// record.
func patchConditions(wanted, current, old map[string]any) (conditions []any, recorded map[string]any) {
	custom := map[string]any{}
	for t, c := range jsonutil.ByType(wanted[conditionsField]) {
		if conditionIndex(defaultConditions, corev1.NodeConditionType(t)) < 0 {
			custom[t] = c
		}
	}
	conditions = applied.ConditionChanges(jsonutil.Objects(wanted[conditionsField]), old, conditionFields)
	return conditions, applied.Previous(custom, old, jsonutil.ByType(current[conditionsField]))
}

// statusFields returns the fields that the status sets, as JSON values.
func statusFields(st corev1.NodeStatus) (map[string]any, error) {
	raw, err := jsonutil.MarshalNoNulls(st)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	// These two fields are always marshalled, even if they are not set.
	info, _ := out["nodeInfo"].(map[string]any)
	for k, v := range info {
		if v == "" {
			delete(info, k)
		}
	}
	if len(info) == 0 {
		delete(out, "nodeInfo")
	}
	if st.DaemonEndpoints == (corev1.NodeDaemonEndpoints{}) {
		delete(out, "daemonEndpoints")
	}
	return out, nil
}
