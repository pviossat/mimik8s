package manifests

import (
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/pviossat/mimik8s/pkg/apis/config/v1alpha1"
)

// TestMirrorPodFieldsMatchPodSpec checks that the template spec has the same
// JSON format as a PodSpec, because decodeMirrorPod relies on it.
func TestMirrorPodFieldsMatchPodSpec(t *testing.T) {
	checkFields(t, "spec", reflect.TypeFor[v1alpha1.MirrorPodTemplateSpec](), reflect.TypeFor[corev1.PodSpec]())
}

func checkFields(t *testing.T, path string, own, core reflect.Type) {
	t.Helper()
	if own == core {
		return
	}
	if own.Kind() != core.Kind() {
		t.Errorf("%s: type %s, want %s", path, own, core)
		return
	}
	switch own.Kind() {
	case reflect.Pointer, reflect.Slice:
		checkFields(t, path, own.Elem(), core.Elem())
	case reflect.Struct:
		coreFields := jsonFields(core)
		for name, typ := range jsonFields(own) {
			if c, ok := coreFields[name]; ok {
				checkFields(t, path+"."+name, typ, c)
			} else {
				t.Errorf("%s.%s is not a field of %s", path, name, core)
			}
		}
	default:
		t.Errorf("%s: type %s, want %s", path, own, core)
	}
}

// jsonFields returns the fields by JSON name. It includes the fields of inlined
// structs.
func jsonFields(typ reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for i := range typ.NumField() {
		f := typ.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if f.Anonymous && name == "" {
			for n, t := range jsonFields(f.Type) {
				out[n] = t
			}
			continue
		}
		out[name] = f.Type
	}
	return out
}
