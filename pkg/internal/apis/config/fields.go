package config

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	yamlv3 "go.yaml.in/yaml/v3"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/yaml"
)

// removedFields explains why the kinds omit some fields of a core Pod or Node.
var removedFields = map[string]string{ //nolint:gosec // G101: field names, not credentials
	"envFrom":                      "a mirror pod cannot refer to a Secret or a ConfigMap: use env with values",
	"secretKeyRef":                 "a mirror pod cannot refer to a Secret: use a value",
	"configMapKeyRef":              "a mirror pod cannot refer to a ConfigMap: use a value",
	"secret":                       "a mirror pod cannot refer to a Secret: use an emptyDir or a hostPath",
	"configMap":                    "a mirror pod cannot refer to a ConfigMap: use an emptyDir or a hostPath",
	"persistentVolumeClaim":        "a mirror pod cannot refer to a claim: use an emptyDir or a hostPath",
	"ephemeral":                    "a mirror pod cannot refer to a claim: use an emptyDir or a hostPath",
	"volumeDevices":                "a mirror pod cannot refer to a claim",
	"serviceAccount":               "a mirror pod cannot have a service account",
	"serviceAccountName":           "a mirror pod cannot have a service account",
	"automountServiceAccountToken": "a mirror pod cannot have a service account",
	"imagePullSecrets":             "a mirror pod cannot refer to a Secret, and mimik8s pulls no image",
	"resourceClaims":               "a mirror pod cannot refer to a claim",
	"nodeName":                     "mimik8s sets it",
	"priority":                     "use priorityClassName",
	"preemptionPolicy":             "use priorityClassName",
	"overhead":                     "use runtimeClassName",
}

var (
	unmarshaler  = reflect.TypeFor[json.Unmarshaler]()
	quantityType = reflect.TypeFor[resource.Quantity]()
)

// checkFields compares a YAML node with the Go type that it decodes into.
// Unlike the decoder, it reports every unknown field and every value of the
// wrong type, with its path and its line number. Field names are
// case-sensitive.
func checkFields(typ reflect.Type, n *yamlv3.Node, path string, line int) (out Issues) {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if n.Kind == yamlv3.AliasNode {
		n = n.Alias
	}
	if n.Tag == "!!null" {
		return nil
	}
	report := func(hint, format string, args ...any) {
		out = append(out, Issue{Path: path, Line: line, Message: fmt.Sprintf(format, args...), Hint: hint})
	}

	kind := typ.Kind()
	switch {
	case reflect.PointerTo(typ).Implements(unmarshaler) || kind != reflect.Struct && kind != reflect.Map && kind != reflect.Slice:
		if err := decodeNode(n, typ); err != nil {
			if typ == quantityType {
				report("write it like 500m, 2 or 128Mi", "invalid quantity %q", n.Value)
			} else {
				report("", "%s", decodeMessage(err))
			}
		}
	case kind == reflect.Slice:
		if n.Kind != yamlv3.SequenceNode {
			report("", "must be a list")
			return out
		}
		for i, e := range n.Content {
			out = append(out, checkFields(typ.Elem(), e, fmt.Sprintf("%s[%d]", path, i), e.Line)...)
		}
	case n.Kind != yamlv3.MappingNode:
		report("", "must be an object")
	default:
		var fields map[string]reflect.Type
		if kind == reflect.Struct {
			fields = jsonFields(typ)
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, value := n.Content[i], n.Content[i+1]
			at := join(path, key.Value)
			if key.Tag == "!!merge" {
				values := []*yamlv3.Node{value}
				if value.Kind == yamlv3.SequenceNode {
					values = value.Content
				}
				for _, v := range values {
					out = append(out, checkFields(typ, v, path, key.Line)...)
				}
				continue
			}
			if kind == reflect.Map {
				out = append(out, checkFields(typ.Elem(), value, at, key.Line)...)
				continue
			}
			field, ok := fields[key.Value]
			if !ok {
				hint := removedFields[key.Value]
				if hint == "" {
					hint = "known fields: " + strings.Join(slices.Sorted(maps.Keys(fields)), ", ")
				}
				out = append(out, Issue{Path: at, Line: key.Line, Message: fmt.Sprintf("unknown field %q", key.Value), Hint: hint})
				continue
			}
			out = append(out, checkFields(field, value, at, key.Line)...)
		}
	}
	return out
}

// decodeNode decodes a YAML node in the same way as the whole manifest, so that
// both accept the same values.
func decodeNode(n *yamlv3.Node, typ reflect.Type) error {
	raw, err := yamlv3.Marshal(n)
	if err != nil {
		return err
	}
	return yaml.Unmarshal(raw, reflect.New(typ).Interface())
}

func decodeMessage(err error) string {
	msg := err.Error()
	for _, prefix := range []string{"error unmarshaling JSON: ", "while decoding JSON: ", "json: "} {
		msg = strings.TrimPrefix(msg, prefix)
	}
	return msg
}

// jsonFields returns the type of each field by JSON name. It includes the
// fields of inlined structs.
func jsonFields(typ reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for i := range typ.NumField() {
		f := typ.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		switch {
		case f.Anonymous && name == "":
			maps.Copy(out, jsonFields(f.Type))
		case name != "" && name != "-":
			out[name] = f.Type
		}
	}
	return out
}
