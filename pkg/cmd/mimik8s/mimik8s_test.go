package mimik8s

import (
	"bytes"
	"errors"
	"flag"
	"strings"
	"testing"

	"k8s.io/klog/v2"

	"github.com/pviossat/mimik8s/pkg/internal/kubelet"
)

func TestParseFlags(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{"missing --manifests", nil, "--manifests is required"},
		{"missing --context", []string{"--manifests", "m", "--no-kubelet-server"}, "--context is required"},
		{"unknown flag", []string{"--nope"}, "flag provided but not defined: -nope"},
		{"positional argument", []string{"--manifests", "m", "--context", "ctx", "extra"}, "unexpected arguments: [extra]"},
		{"no serving certificate", []string{"--manifests", "m", "--context", "ctx"}, "a serving certificate is required when mimik8s serves the kubelet metrics endpoint"},
		{"cert file and CSR together", []string{"--manifests", "m", "--context", "ctx", "--serving-cert", "c", "--request-serving-cert"}, "choose either"},
		{"cert without key", []string{"--manifests", "m", "--context", "ctx", "--serving-cert", "c"}, "both --serving-cert and --serving-key are required"},
		{"key without cert", []string{"--manifests", "m", "--context", "ctx", "--serving-key", "k"}, "both --serving-cert and --serving-key are required"},
		{"invalid --listen", []string{"--manifests", "m", "--context", "ctx", "--request-serving-cert", "--listen", "nonsense"}, "parse --listen"},
		{"invalid --listen port", []string{"--manifests", "m", "--context", "ctx", "--request-serving-cert", "--listen", ":http"}, "parse --listen port"},
		{"--listen port out of range", []string{"--manifests", "m", "--context", "ctx", "--request-serving-cert", "--listen", ":70000"}, "parse --listen port"},
		{"no kubelet server with a cert file", []string{"--manifests", "m", "--context", "ctx", "--no-kubelet-server", "--serving-cert", "c"}, "--no-kubelet-server cannot be used with"},
		{"no kubelet server with a CSR", []string{"--manifests", "m", "--context", "ctx", "--no-kubelet-server", "--request-serving-cert"}, "--no-kubelet-server cannot be used with"},
		{"kubelet unit pattern", []string{"--manifests", "m", "--context", "ctx", "--no-kubelet-server", "--stop-kubelet-unit", "kube*"}, "want the name of one unit"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			_, err := parseFlags(tt.args, &out)
			if err == nil {
				t.Fatalf("got no error, want %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("error %q lacks %q", err, tt.wantErr)
			}
			if !strings.Contains(out.String(), tt.wantErr) || !strings.Contains(out.String(), "Usage of mimik8s") {
				t.Errorf("output lacks the error or the usage:\n%s", out.String())
			}
		})
	}
}

func TestParseFlagsValid(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want options
	}{
		{
			name: "certificate files",
			args: []string{"--manifests", "m", "--context", "ctx", "--serving-cert", "c", "--serving-key", "k", "--listen", "127.0.0.1:8443"},
			want: options{manifestsDir: "m", context: "ctx", listen: "127.0.0.1:8443", port: 8443,
				cert: kubelet.CertOptions{CertFile: "c", KeyFile: "k"}},
		},
		{
			name: "CSR and default listen",
			args: []string{"--manifests", "m", "--context", "ctx", "--kube-config", "kc", "--request-serving-cert"},
			want: options{manifestsDir: "m", context: "ctx", kubeConfig: "kc", listen: ":10250", port: 10250,
				cert: kubelet.CertOptions{RequestFromAPIServer: true}},
		},
		{
			name: "no kubelet server",
			args: []string{"--manifests", "m", "--context", "ctx", "--no-kubelet-server"},
			want: options{manifestsDir: "m", context: "ctx", listen: ":10250", noKubeletServer: true},
		},
		{
			name: "stop the kubelet unit",
			args: []string{"--manifests", "m", "--context", "ctx", "--no-kubelet-server", "--stop-kubelet-unit", "kubelet.service"},
			want: options{manifestsDir: "m", context: "ctx", listen: ":10250", noKubeletServer: true, stopKubeletUnit: "kubelet.service"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			got, err := parseFlags(tt.args, &out)
			if err != nil {
				t.Fatalf("unexpected error: %v\n%s", err, out.String())
			}
			if got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
			if out.Len() != 0 {
				t.Errorf("unexpected output:\n%s", out.String())
			}
		})
	}
}

func TestParseFlagsHelp(t *testing.T) {
	var out bytes.Buffer
	_, err := parseFlags([]string{"-h"}, &out)
	if !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("got %v, want flag.ErrHelp", err)
	}
	if !strings.Contains(out.String(), "-manifests") {
		t.Errorf("usage lacks the flags:\n%s", out.String())
	}
}

func TestParseFlagsVerbosity(t *testing.T) {
	t.Cleanup(klog.CaptureState().Restore)
	var out bytes.Buffer
	if _, err := parseFlags([]string{"--manifests", "m", "--context", "ctx", "--no-kubelet-server", "-v", "4"}, &out); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !klog.V(4).Enabled() || klog.V(5).Enabled() {
		t.Error("-v 4 does not set the verbosity to 4")
	}
	if _, err := parseFlags([]string{"--manifests", "m", "--context", "ctx", "--no-kubelet-server", "-v", "nope"}, &out); err == nil {
		t.Error("-v nope: got no error")
	}
}
