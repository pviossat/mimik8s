package config

import (
	"reflect"

	yamlv3 "go.yaml.in/yaml/v3"
	"sigs.k8s.io/yaml"

	"github.com/pviossat/mimik8s/pkg/apis/config/v1alpha1"
)

func DecodeEmulatedNode(doc []byte) (*v1alpha1.EmulatedNode, error) {
	return decode(doc, validateEmulatedNode)
}

// DecodePodPatch decodes strictly, so that a field a node cannot patch, such as
// the labels or the spec, is an error.
func DecodePodPatch(doc []byte) (*v1alpha1.PodPatch, error) {
	return decode(doc, validatePodPatch)
}

// DecodeMirrorPod decodes strictly, so that a field a mirror pod cannot have, such
// as the service account, is an error.
func DecodeMirrorPod(doc []byte) (*v1alpha1.MirrorPod, error) {
	return decode(doc, validateMirrorPod)
}

func DecodePodMetrics(doc []byte) (*v1alpha1.PodMetrics, error) {
	return decode(doc, validatePodMetrics)
}

// decode decodes strictly: a misspelled or misplaced field is an error. It
// returns any validation errors as Issues, with their line numbers in doc.
func decode[T any](doc []byte, validate func(*T) Issues) (*T, error) {
	var root yamlv3.Node
	if err := yamlv3.Unmarshal(doc, &root); err != nil {
		return nil, Issues{yamlIssue(err)}
	}
	var out T
	if len(root.Content) > 0 {
		if issues := checkFields(reflect.TypeFor[T](), root.Content[0], "", root.Content[0].Line); len(issues) > 0 {
			return nil, issues
		}
	}
	// UnmarshalStrict also rejects duplicate fields.
	if err := yaml.UnmarshalStrict(doc, &out); err != nil {
		return nil, Issues{yamlIssue(err)}
	}
	if issues := validate(&out); len(issues) > 0 {
		for i := range issues {
			issues[i].Line = Line(doc, issues[i].Path)
		}
		return nil, issues
	}
	return &out, nil
}
