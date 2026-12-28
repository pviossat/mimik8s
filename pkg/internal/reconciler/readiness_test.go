package reconciler

import (
	"bytes"
	"io"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/tools/cache"
	"k8s.io/klog/v2"

	"github.com/pviossat/mimik8s/pkg/internal/testutil"
)

func TestLogReadiness(t *testing.T) {
	t.Cleanup(klog.CaptureState().Restore)
	var out bytes.Buffer
	klog.LogToStderr(false)
	// klog also writes warnings to the output of the lower severities.
	klog.SetOutput(io.Discard)
	klog.SetOutputBySeverity("INFO", &out)

	r, _ := testReconciler(t, nil)
	nodes := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{})
	r.nodes = corelisters.NewNodeLister(nodes)

	// check calls logReadiness twice and expects a single line.
	check := func(severity, want string) {
		t.Helper()
		out.Reset()
		r.logReadiness()
		r.logReadiness()
		klog.Flush()
		got := out.String()
		if strings.Count(got, "\n") != 1 || !strings.HasPrefix(got, severity) || !strings.HasSuffix(got, "] "+want+"\n") {
			t.Errorf("got %q, want one %s line %q", got, severity, want)
		}
	}

	check("W", "Node n is not ready")
	node := testutil.Node()
	node.Status.Conditions = []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}}
	if err := nodes.Add(node); err != nil {
		t.Fatal(err)
	}
	check("I", "Node n is ready")
	if err := nodes.Delete(node); err != nil {
		t.Fatal(err)
	}
	check("W", "Node n is not ready")
}
