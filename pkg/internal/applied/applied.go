// Package applied manages the record of the changes that mimik8s made to an
// object. The record is a single annotation on the object. It is written in the
// same request as the changes, so that mimik8s can undo them even after a
// crash.
package applied

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/pviossat/mimik8s/pkg/internal/annotations"
)

func Has(obj metav1.Object) bool {
	_, ok := obj.GetAnnotations()[annotations.Applied]
	return ok
}

// Changed reports whether mimik8s changed an object that it may have to restore.
// One of the two annotations is enough, as another actor can remove the other.
func Changed(obj metav1.Object) bool { return annotations.IsAdopted(obj) || Has(obj) }

// Read decodes the record of an object. If the record is missing or invalid,
// for example because another actor changed it, Read returns an empty record:
// there is nothing to undo.
func Read[T any](obj metav1.Object) T {
	var rec, empty T
	if err := json.Unmarshal([]byte(obj.GetAnnotations()[annotations.Applied]), &rec); err != nil {
		return empty
	}
	return rec
}

// Lost reports whether mimik8s changed the object, but its record of type T is
// missing or invalid. The previous values are then unknown.
func Lost[T any](obj metav1.Object) bool {
	var rec T
	return annotations.IsAdopted(obj) &&
		json.Unmarshal([]byte(obj.GetAnnotations()[annotations.Applied]), &rec) != nil
}

// Previous returns the value to restore for each wanted key: the recorded value
// if the key is recorded, or else the current value. The value is null if the
// key did not exist.
func Previous(wanted, recorded, current map[string]any) map[string]any {
	out := make(map[string]any, len(wanted))
	for k := range wanted {
		prev, ok := recorded[k]
		if !ok {
			prev = current[k]
		}
		out[k] = prev
	}
	return out
}

// Set adds to changes the annotation change that replaces the record of live
// with rec. If rec is empty, the annotation is removed.
func Set[T any](changes map[string]any, live metav1.Object, rec T) error {
	raw, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	cur, exists := live.GetAnnotations()[annotations.Applied]
	switch {
	case string(raw) == "{}":
		if exists {
			changes[annotations.Applied] = nil
		}
	case cur != string(raw):
		changes[annotations.Applied] = string(raw)
	}
	return nil
}

// MapChanges compares labels or annotations. changes holds the keys to patch,
// with null for a key to remove. rec holds the value to restore for each wanted
// key, with null for a key that did not exist.
func MapChanges(live, want map[string]string, old map[string]*string) (changes map[string]any, rec map[string]*string) {
	changes, rec = map[string]any{}, map[string]*string{}
	for k, v := range want {
		cur, exists := live[k]
		prev, ours := old[k]
		if !ours && exists {
			prev = &cur
		}
		rec[k] = prev
		if !exists || cur != v {
			changes[k] = v
		}
	}
	for k, prev := range old {
		if _, ok := want[k]; ok || annotations.Reserved(k) {
			continue
		}
		if prev != nil {
			changes[k] = *prev
		} else {
			changes[k] = nil
		}
	}
	return changes, rec
}

// FinalizerChanges returns the finalizers to add, the finalizers to remove, and
// the new record: the wanted finalizers that mimik8s added.
func FinalizerChanges(live metav1.Object, want, old []string) (add, remove, rec []string) {
	cur := live.GetFinalizers()
	for _, f := range want {
		switch {
		case slices.Contains(cur, f):
			// mimik8s must not remove a finalizer that it did not add.
			if slices.Contains(old, f) {
				rec = append(rec, f)
			}
		case live.GetDeletionTimestamp() == nil:
			// The API server rejects a new finalizer on an object being deleted.
			add = append(add, f)
			rec = append(rec, f)
		}
	}
	for _, f := range old {
		if !slices.Contains(want, f) && slices.Contains(cur, f) {
			remove = append(remove, f)
		}
	}
	return add, remove, rec
}

// ConditionChanges returns the wanted conditions in their original order, which
// the object keeps, followed by the previous values of the conditions that are
// no longer wanted. Conditions merge by field, so each condition explicitly
// clears the optional fields that it does not set.
func ConditionChanges(wanted []map[string]any, old map[string]any, optional []string) []any {
	var out []any
	add := func(c map[string]any) {
		c = maps.Clone(c)
		for _, field := range optional {
			if _, ok := c[field]; !ok {
				c[field] = nil
			}
		}
		out = append(out, c)
	}
	for _, c := range wanted {
		add(c)
	}
	for _, t := range slices.Sorted(maps.Keys(old)) {
		if slices.ContainsFunc(wanted, func(c map[string]any) bool { return c["type"] == t }) {
			continue
		}
		if prev, _ := old[t].(map[string]any); prev != nil {
			add(prev)
		} else {
			out = append(out, map[string]any{"type": t, "$patch": "delete"})
		}
	}
	return out
}

// MetaPatch returns the metadata of a strategic merge patch, without the empty
// fields.
func MetaPatch(labels, annots map[string]any, addFinalizers, removeFinalizers []string) map[string]any {
	meta := map[string]any{}
	for k, v := range map[string]any{
		"labels":                              labels,
		"annotations":                         annots,
		"finalizers":                          addFinalizers,
		"$deleteFromPrimitiveList/finalizers": removeFinalizers,
	} {
		if reflect.ValueOf(v).Len() > 0 {
			meta[k] = v
		}
	}
	return meta
}

func SortedSet(list []string) []string {
	list = slices.Clone(list)
	slices.Sort(list)
	return slices.Compact(list)
}
