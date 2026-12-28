package applied

import (
	"reflect"
	"slices"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/pviossat/mimik8s/pkg/internal/annotations"
)

type record struct {
	Fields map[string]any `json:"fields,omitempty"`
}

func object(annots map[string]string) *metav1.ObjectMeta {
	return &metav1.ObjectMeta{Annotations: annots}
}

func TestReadAndLost(t *testing.T) {
	tests := []struct {
		name     string
		annots   map[string]string
		has      bool
		lost     bool
		recorded bool
	}{
		{name: "untouched object"},
		{name: "valid record", annots: map[string]string{annotations.Managed: annotations.Adopted, annotations.Applied: `{"fields":{"a":1}}`}, has: true, recorded: true},
		{name: "missing record", annots: map[string]string{annotations.Managed: annotations.Adopted}, lost: true},
		{name: "broken record", annots: map[string]string{annotations.Managed: annotations.Adopted, annotations.Applied: `{"fields":{"a":1},`}, has: true, lost: true},
		{name: "record of another type", annots: map[string]string{annotations.Managed: annotations.Adopted, annotations.Applied: `{"fields":[1]}`}, has: true, lost: true},
		{name: "owned object without a record", annots: map[string]string{annotations.Managed: annotations.Owned}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			obj := object(tt.annots)
			if Has(obj) != tt.has || Lost[record](obj) != tt.lost {
				t.Errorf("Has = %v, Lost = %v", Has(obj), Lost[record](obj))
			}
			if got := Read[record](obj); (got.Fields != nil) != tt.recorded {
				t.Errorf("Read = %+v", got)
			}
		})
	}
}

func TestPrevious(t *testing.T) {
	got := Previous(
		map[string]any{"recorded": "w", "recorded null": "w", "new": "w", "absent": "w"},
		map[string]any{"recorded": "before", "recorded null": nil, "unwanted": "before"},
		map[string]any{"recorded": "live", "recorded null": "live", "new": "live", "unwanted": "live"})
	want := map[string]any{"recorded": "before", "recorded null": nil, "new": "live", "absent": nil}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestSet(t *testing.T) {
	full := record{Fields: map[string]any{"a": "b"}}
	const raw = `{"fields":{"a":"b"}}`
	tests := []struct {
		name string
		live map[string]string
		rec  record
		want map[string]any
	}{
		{"new record", nil, full, map[string]any{annotations.Applied: raw}},
		{"same record", map[string]string{annotations.Applied: raw}, full, map[string]any{}},
		{"changed record", map[string]string{annotations.Applied: "{}"}, full, map[string]any{annotations.Applied: raw}},
		{"empty record", map[string]string{annotations.Applied: raw}, record{}, map[string]any{annotations.Applied: nil}},
		{"empty record on an untouched object", nil, record{}, map[string]any{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := map[string]any{}
			if err := Set(got, object(tt.live), tt.rec); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("changes = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestMapChanges follows a map through two versions of the manifest and the
// undo.
func TestMapChanges(t *testing.T) {
	live := map[string]string{"k": "before", "ext": "keep"}
	apply := func(want map[string]string, old map[string]*string) (map[string]any, map[string]*string) {
		changes, rec := MapChanges(live, want, old)
		for k, v := range changes {
			if v == nil {
				delete(live, k)
			} else {
				live[k] = v.(string)
			}
		}
		return changes, rec
	}

	_, rec := apply(map[string]string{"k": "v1", "new": "1"}, nil)
	if rec["k"] == nil || *rec["k"] != "before" || rec["new"] != nil || len(rec) != 2 {
		t.Errorf("record = %v", rec)
	}
	if changes, _ := MapChanges(live, map[string]string{"k": "v1", "new": "1"}, rec); len(changes) != 0 {
		t.Errorf("a map in sync gets %v", changes)
	}
	_, rec = apply(map[string]string{"k": "v2"}, rec)
	if len(rec) != 1 || *rec["k"] != "before" {
		t.Errorf("the previous value was replaced: %v", rec)
	}
	if _, ok := live["new"]; ok || live["k"] != "v2" {
		t.Errorf("live = %v", live)
	}
	apply(nil, rec)
	if want := map[string]string{"k": "before", "ext": "keep"}; !reflect.DeepEqual(live, want) {
		t.Errorf("undone = %v, want %v", live, want)
	}
}

// TestMapChangesSkipsReserved checks that a record changed by another actor
// cannot remove the annotations that mimik8s itself sets.
func TestMapChangesSkipsReserved(t *testing.T) {
	changes, _ := MapChanges(nil, nil, map[string]*string{annotations.Managed: nil, annotations.Mirror: nil, "a": nil})
	if want := map[string]any{"a": nil}; !reflect.DeepEqual(changes, want) {
		t.Errorf("changes = %v, want %v", changes, want)
	}
}

func TestFinalizerChanges(t *testing.T) {
	tests := []struct {
		name             string
		live, want, old  []string
		deleted          bool
		add, remove, rec []string
	}{
		{name: "added", want: []string{"f"}, add: []string{"f"}, rec: []string{"f"}},
		{name: "already set by another actor", live: []string{"f"}, want: []string{"f"}},
		{name: "in sync", live: []string{"f"}, want: []string{"f"}, old: []string{"f"}, rec: []string{"f"}},
		{name: "no longer wanted", live: []string{"f", "ext"}, old: []string{"f"}, remove: []string{"f"}},
		{name: "already removed", old: []string{"f"}},
		{name: "object being deleted", live: []string{"g"}, want: []string{"f"}, old: []string{"g"}, deleted: true, remove: []string{"g"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			live := &metav1.ObjectMeta{Finalizers: tt.live}
			if tt.deleted {
				live.DeletionTimestamp = &metav1.Time{}
			}
			add, remove, rec := FinalizerChanges(live, tt.want, tt.old)
			if !slices.Equal(add, tt.add) || !slices.Equal(remove, tt.remove) || !slices.Equal(rec, tt.rec) {
				t.Errorf("add %v, remove %v, record %v", add, remove, rec)
			}
		})
	}
}

func TestConditionChanges(t *testing.T) {
	got := ConditionChanges(
		[]map[string]any{{"type": "Z", "status": "True"}, {"type": "A", "reason": "r"}},
		map[string]any{"A": map[string]any{"type": "A"}, "C": nil, "B": map[string]any{"type": "B", "status": "False"}},
		[]string{"reason"})
	want := []any{
		map[string]any{"type": "Z", "status": "True", "reason": nil},
		map[string]any{"type": "A", "reason": "r"},
		map[string]any{"type": "B", "status": "False", "reason": nil},
		map[string]any{"type": "C", "$patch": "delete"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
