package systemd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeSystemctl puts a systemctl first in PATH that records its arguments in the
// returned file, then runs script.
func fakeSystemctl(t *testing.T, script string) string {
	t.Helper()
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	body := "#!/bin/sh\necho \"$@\" >>'" + calls + "'\n" + script + "\n"
	if err := os.WriteFile(filepath.Join(dir, "systemctl"), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return calls
}

func TestStopStart(t *testing.T) {
	calls := fakeSystemctl(t, "exit 0")
	if err := Stop("kubelet.service"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := Start("kubelet.service"); err != nil {
		t.Fatalf("Start: %v", err)
	}
	got, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if want := "stop -- kubelet.service\nstart -- kubelet.service\n"; string(got) != want {
		t.Errorf("got calls %q, want %q", got, want)
	}
}

func TestErrorHasOutput(t *testing.T) {
	fakeSystemctl(t, "echo 'Unit nope.service not loaded.' >&2; exit 5")
	for verb, f := range map[string]func(string) error{"stop": Stop, "start": Start} {
		err := f("nope.service")
		if err == nil {
			t.Errorf("%s: got no error", verb)
			continue
		}
		for _, want := range []string{"systemctl " + verb + " nope.service", "exit status 5", "Unit nope.service not loaded."} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("%s: error %q lacks %q", verb, err, want)
			}
		}
	}
}
