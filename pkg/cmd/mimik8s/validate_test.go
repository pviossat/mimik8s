package mimik8s

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pviossat/mimik8s/pkg/internal/manifests"
)

// validManifests returns a directory with the smallest valid manifests.
func validManifests(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	node := "apiVersion: mimik8s.sh/v1alpha1\nkind: EmulatedNode\nmetadata:\n  name: node-a\n"
	if err := os.WriteFile(filepath.Join(dir, "node.yaml"), []byte(node), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name           string
		args           []string
		code           int
		stdout, stderr string
	}{
		{"valid", []string{"--manifests", validManifests(t)}, exitValid, "valid, ", ""},
		{"invalid", []string{"--manifests", t.TempDir()}, exitInvalid, "error: no EmulatedNode manifest", ""},
		{"missing directory", []string{"--manifests", "nope"}, exitUsage, "", "read manifests dir"},
		{"no directory", nil, exitUsage, "", "--manifests is required"},
		{"unknown format", []string{"--manifests", "m", "-o", "xml"}, exitUsage, "", "unknown output format"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			if code := validate(tt.args, &out, &errOut); code != tt.code {
				t.Errorf("exit code %d, want %d", code, tt.code)
			}
			if !strings.Contains(out.String(), tt.stdout) || !strings.Contains(errOut.String(), tt.stderr) {
				t.Errorf("stdout %q, stderr %q", out.String(), errOut.String())
			}
		})
	}
}

func TestValidateJSON(t *testing.T) {
	var out, errOut bytes.Buffer
	validate([]string{"--manifests", validManifests(t), "-o", "json"}, &out, &errOut)
	var r manifests.Report
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if !r.Valid || r.Hash == "" || r.Errors == nil || r.Warnings == nil {
		t.Errorf("report = %+v, want empty lists rather than null", r)
	}
}
