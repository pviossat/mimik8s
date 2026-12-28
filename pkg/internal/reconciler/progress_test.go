package reconciler

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"k8s.io/apimachinery/pkg/runtime"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/klog/v2"

	"github.com/pviossat/mimik8s/pkg/internal/manifests"
)

type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) has(s string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Contains(b.buf.String(), s)
}

// captureLog must be called before runTest, so that the log output is restored
// after the reconciler stops.
func captureLog(t *testing.T) *logBuffer {
	t.Helper()
	t.Cleanup(klog.CaptureState().Restore)
	var fs flag.FlagSet
	klog.InitFlags(&fs)
	if err := fs.Set("logtostderr", "false"); err != nil {
		t.Fatal(err)
	}
	b := &logBuffer{}
	klog.SetOutput(b)
	return b
}

func hashOf(t *testing.T, dir string) string {
	t.Helper()
	r, err := manifests.Validate(dir)
	if err != nil {
		t.Fatal(err)
	}
	return r.Hash
}

func TestProgressIgnoresASyncStartedBefore(t *testing.T) {
	log := captureLog(t)
	var p progress
	p.start("v1", []string{"a"})
	gen := p.begin("a")
	p.start("v2", []string{"a"})
	p.end("pod", "a", gen, nil)
	if klog.Flush(); log.has("applied") {
		t.Fatal("a sync of the former manifests counts")
	}
	p.end("pod", "a", p.begin("a"), nil)
	if klog.Flush(); !log.has("manifests v2: applied") {
		t.Error("v2 is not reported applied")
	}
}

func TestProgressHeld(t *testing.T) {
	log := captureLog(t)
	var p progress
	p.start("v1", []string{"a"})
	gen := p.begin("a")
	p.hold("a", "held by x")
	p.end("pod", "a", gen, nil)
	if klog.Flush(); !log.has("manifests v1: not applied yet, waiting: pod a: held by x") || log.has(": applied") {
		t.Error("the held pod is not reported")
	}
	p.end("pod", "a", p.begin("a"), nil)
	if klog.Flush(); !log.has("manifests v1: applied") {
		t.Error("v1 is not reported applied once the pod is released")
	}
}

// TestRunReportsEachVersion follows the manifest versions through the log, as
// an agent does.
func TestRunReportsEachVersion(t *testing.T) {
	log := captureLog(t)
	var dir string
	_, cs, _ := runTest(t, func(d string) { dir = d })
	expect := func(msg string) {
		t.Helper()
		line := "manifests " + hashOf(t, dir) + ": " + msg
		eventually(t, line, func() bool { klog.Flush(); return log.has(line) })
	}
	first := hashOf(t, dir)
	expect("applied")

	writeFile(t, dir, "pod.yaml", podFile+"# comment\n")
	expect("unchanged")
	writeFile(t, dir, "pod.yaml", podFile)
	eventually(t, "the first version is back", func() bool { klog.Flush(); return log.has("manifests " + first + ": unchanged") })

	writeFile(t, dir, "bad.yaml", "kind: [\n")
	expect("rejected, keeping " + first)
	if err := os.Remove(filepath.Join(dir, "bad.yaml")); err != nil {
		t.Fatal(err)
	}

	var refuse atomic.Bool
	refuse.Store(true)
	cs.PrependReactor("create", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		return refuse.Load(), nil, errors.New("no PriorityClass")
	})
	writeFile(t, dir, "b.yaml", strings.Replace(podFile, "name: a", "name: b", 1))
	expect("not applied yet, retrying: pod default/b: create mirror pod: no PriorityClass")
	if log.has("manifests " + hashOf(t, dir) + ": applied") {
		t.Error("reported applied although the pod is refused")
	}
	refuse.Store(false)
	expect("applied")
}
