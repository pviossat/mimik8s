// Package jsonutil handles decoded JSON values.
package jsonutil

import "encoding/json"

// MarshalNoNulls marshals v without null values. Unset timestamps marshal to
// null, which a strategic merge patch interprets as a deletion.
func MarshalNoNulls(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var generic any
	if err := json.Unmarshal(raw, &generic); err != nil {
		return nil, err
	}
	DropNulls(generic)
	return json.Marshal(generic)
}

// DropNulls removes the null fields from the objects in v, in place and at any
// depth.
func DropNulls(v any) {
	switch t := v.(type) {
	case map[string]any:
		for k, e := range t {
			if e == nil {
				delete(t, k)
			} else {
				DropNulls(e)
			}
		}
	case []any:
		for _, e := range t {
			DropNulls(e)
		}
	}
}

func Objects(v any) []map[string]any {
	list, _ := v.([]any)
	out := make([]map[string]any, 0, len(list))
	for _, e := range list {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// ByType indexes a JSON list of objects, such as conditions, by their type.
func ByType(v any) map[string]any {
	out := map[string]any{}
	for _, c := range Objects(v) {
		if t, ok := c["type"].(string); ok {
			out[t] = c
		}
	}
	return out
}
