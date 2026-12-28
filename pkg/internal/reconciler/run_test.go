package reconciler

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/watch"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/pviossat/mimik8s/pkg/internal/annotations"
	"github.com/pviossat/mimik8s/pkg/internal/manifests"
	"github.com/pviossat/mimik8s/pkg/internal/nodepatch"
)

// reactBudget is much shorter than the heartbeat interval, so a reaction within
// this time can only be caused by an event.
const reactBudget = heartbeatInterval / 2

const (
	nodeFile = "apiVersion: mimik8s.sh/v1alpha1\nkind: EmulatedNode\nmetadata: {name: \"n\"}\nspec: {template: {status: {capacity: {cpu: 4}}}}\n"
	podFile  = "apiVersion: mimik8s.sh/v1alpha1\nkind: MirrorPod\nmetadata: {name: a}\nspec:\n  template:\n    spec: {containers: [{name: main, image: i}]}\n"
)

// runTest runs a reconciler on a fake cluster, which gives a UID to each new
// object. stale, if set, changes the directory after the manifests are loaded.
func runTest(t *testing.T, stale func(dir string)) (r *Reconciler, cs *fake.Clientset, stop func()) {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, dir, "node.yaml", nodeFile)
	writeFile(t, dir, "pod.yaml", podFile)
	m, err := manifests.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if stale != nil {
		stale(dir)
	}

	cs = fake.NewSimpleClientset()
	var uid atomic.Int64
	cs.PrependReactor("create", "*", func(a k8stesting.Action) (bool, runtime.Object, error) {
		obj := a.(k8stesting.CreateAction).GetObject().(metav1.Object)
		obj.SetUID(types.UID(time.Duration(uid.Add(1)).String()))
		return false, nil, nil
	})
	// The fake watch does not replay earlier changes. Count the watches, so that
	// the test changes nothing before they start.
	var watches atomic.Int32
	cs.PrependWatchReactor("*", func(a k8stesting.Action) (bool, watch.Interface, error) {
		w, err := cs.Tracker().Watch(a.GetResource(), a.GetNamespace())
		watches.Add(1)
		return true, w, err
	})

	r = New(cs, m, 10250, false)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx, dir) }()
	stopped := false
	stop = func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Run: %v", err)
			}
		case <-time.After(reactBudget):
			t.Error("Run did not stop")
		}
	}
	t.Cleanup(stop)
	eventually(t, "the watches start", func() bool { return watches.Load() == 2 })
	eventually(t, "the pod runs", func() bool { p := getPod(t, cs, "a"); return p != nil && p.Status.Phase == corev1.PodRunning })
	return r, cs, stop
}

func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(reactBudget); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("not within %s: %s", reactBudget, what)
}

func getNode(cs *fake.Clientset) *corev1.Node {
	n, err := cs.CoreV1().Nodes().Get(context.Background(), "n", metav1.GetOptions{})
	if err != nil {
		return nil
	}
	return n
}

// TestRunRecreatesDeletedNode checks that the sync loop retries a failed node
// creation, and that the mirror pod is recreated for the new node.
func TestRunRecreatesDeletedNode(t *testing.T) {
	_, cs, _ := runTest(t, nil)
	var failures atomic.Int32
	cs.PrependReactor("create", "nodes", func(k8stesting.Action) (bool, runtime.Object, error) {
		if failures.Add(1) <= 3 {
			return true, nil, apierrors.NewInternalError(errors.New("try again"))
		}
		return false, nil, nil
	})
	former := getNode(cs).UID
	if err := cs.CoreV1().Nodes().Delete(context.Background(), "n", metav1.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the node is back and Ready", func() bool {
		n := getNode(cs)
		return n != nil && n.UID != former && nodepatch.IsReady(n)
	})
	eventually(t, "the pod belongs to the new node", func() bool {
		p := getPod(t, cs, "a")
		return p != nil && len(p.OwnerReferences) == 1 && p.OwnerReferences[0].UID == getNode(cs).UID
	})
}

func TestRunRevertsNodeUpdate(t *testing.T) {
	_, cs, _ := runTest(t, nil)
	n := getNode(cs)
	n.Status.Conditions[3].Status = corev1.ConditionFalse
	delete(n.Annotations, annotations.Managed)
	if _, err := cs.CoreV1().Nodes().Update(context.Background(), n, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the node update is reverted", func() bool {
		n := getNode(cs)
		return nodepatch.IsReady(n) && annotations.IsOwned(n)
	})
}

func TestRunAppliesFilesChangedBeforeTheWatch(t *testing.T) {
	_, cs, _ := runTest(t, func(dir string) {
		writeFile(t, dir, "pod.yaml", podFile+"    status: {podIP: 10.0.0.9}\n")
	})
	eventually(t, "the pod IP is applied", func() bool { return getPod(t, cs, "a").Status.PodIP == "10.0.0.9" })
}

func TestRestoreAfterStop(t *testing.T) {
	r, cs, stop := runTest(t, nil)
	eventually(t, "the capacity is applied", func() bool { return getNode(cs).Status.Capacity.Cpu().Value() == 4 })
	stop()
	// Simulate a crash: the record stays on the node.
	if _, ok := getNode(cs).Annotations[annotations.Applied]; !ok {
		t.Fatal("the node has no record")
	}
	if err := r.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	node := getNode(cs)
	if node == nil {
		t.Fatal("the node that mimik8s created is gone")
	}
	if !node.Spec.Unschedulable {
		t.Error("the node is not cordoned")
	}
	if _, ok := node.Annotations[annotations.Managed]; ok {
		t.Error("the node keeps the managed annotation")
	}
	if _, ok := node.Annotations[annotations.Applied]; ok {
		t.Error("the node keeps the applied annotation")
	}
	if getPod(t, cs, "a") != nil {
		t.Error("the pod that mimik8s created is still there")
	}
}
