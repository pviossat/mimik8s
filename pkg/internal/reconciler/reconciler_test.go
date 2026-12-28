package reconciler

import (
	"context"
	"slices"
	"strings"
	"testing"

	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
	corelisters "k8s.io/client-go/listers/core/v1"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/client-go/tools/cache"

	"github.com/pviossat/mimik8s/pkg/internal/annotations"
	"github.com/pviossat/mimik8s/pkg/internal/applied"
	"github.com/pviossat/mimik8s/pkg/internal/manifests"
	"github.com/pviossat/mimik8s/pkg/internal/podpatch"
	"github.com/pviossat/mimik8s/pkg/internal/testutil"
)

func testManifests(t *testing.T, pods ...*corev1.Pod) *manifests.Manifests {
	t.Helper()
	m := &manifests.Manifests{Node: testutil.Node()}
	for _, pod := range pods {
		status, err := podpatch.OverlayFromStatus(pod.Status)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.AddPod(pod, status); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

// testReconciler returns a reconciler for the manifest pods. The live pods are
// in both the fake API server and the informer cache.
func testReconciler(t *testing.T, pods []*corev1.Pod, live ...*corev1.Pod) (*Reconciler, *fake.Clientset) {
	t.Helper()
	objs := make([]runtime.Object, len(live))
	indexer := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{})
	for i, p := range live {
		objs[i] = p
		if err := indexer.Add(p); err != nil {
			t.Fatal(err)
		}
	}
	cs := fake.NewSimpleClientset(objs...)
	r := New(cs, testManifests(t, pods...), 10250, false)
	r.node = &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "n", UID: "node-uid"}}
	r.pods = corelisters.NewPodLister(indexer)
	nodes := cache.NewIndexer(cache.MetaNamespaceKeyFunc, cache.Indexers{})
	r.nodes = corelisters.NewNodeLister(nodes)
	return r, cs
}

// getPod returns a pod of the default namespace, or nil if it does not exist.
func getPod(t *testing.T, cs *fake.Clientset, name string) *corev1.Pod {
	t.Helper()
	p, err := cs.CoreV1().Pods("default").Get(context.Background(), name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func mustGetPod(t *testing.T, cs *fake.Clientset, name string) *corev1.Pod {
	t.Helper()
	p := getPod(t, cs, name)
	if p == nil {
		t.Fatalf("pod %s does not exist", name)
	}
	return p
}

// syncOnce syncs a pod with its MirrorPod want, which is nil if there is none.
// It returns the live pod, or nil if it does not exist, and the actions of the
// sync.
func syncOnce(t *testing.T, name string, want, live *corev1.Pod, patches ...*manifests.PodPatch) (*corev1.Pod, []string) {
	t.Helper()
	var pods, lives []*corev1.Pod
	if want != nil {
		pods = append(pods, want)
	}
	if live != nil {
		lives = append(lives, live.DeepCopy())
	}
	r, cs := testReconciler(t, pods, lives...)
	r.state.Load().PodPatches = patches
	if err := r.syncPod(context.Background(), "default/"+name); err != nil {
		t.Fatal(err)
	}
	acts := verbs(cs)
	return getPod(t, cs, name), acts
}

// verbs lists the pod actions as verb or verb/subresource.
func verbs(cs *fake.Clientset) []string {
	var out []string
	for _, a := range cs.Actions() {
		if a.GetResource().Resource != "pods" {
			continue
		}
		v := a.GetVerb()
		if a.GetSubresource() != "" {
			v += "/" + a.GetSubresource()
		}
		out = append(out, v)
	}
	return out
}

// livePod returns the pod as mimik8s creates it. If the pod is not owned, the
// annotations that mimik8s adds are omitted.
func livePod(t *testing.T, r *Reconciler, name string, owned bool, finalizers ...string) *corev1.Pod {
	t.Helper()
	dp := r.state.Load().Desired["default/"+name]
	p := podpatch.NewPod(dp.Pod, dp.Hash, nodeOwner(r.node))
	p.UID = "live-uid"
	p.Finalizers = finalizers
	if !owned {
		p.Annotations = nil
	}
	return p
}

func TestSyncPod(t *testing.T) {
	changed := testutil.Pod("a")
	changed.Spec.Containers[0].Image = "pause:2"
	outdated := func(p *corev1.Pod) { p.Annotations[annotations.Mirror] = "old" }
	deleted := func(p *corev1.Pod) { p.DeletionTimestamp = &metav1.Time{} }

	// The live pod is owned, unless the case changes it.
	tests := []struct {
		name string
		live func(p *corev1.Pod)
		pod  *corev1.Pod
		want []string
	}{
		{"pod without a status gets one", func(*corev1.Pod) {}, testutil.Pod("a"), []string{"patch/status"}},
		{"changed mirror pod is recreated", outdated, changed, []string{"delete", "create", "patch/status"}},
		{"changed mirror pod held by a finalizer waits", func(p *corev1.Pod) {
			outdated(p)
			p.Finalizers = []string{"f"}
		}, changed, []string{"delete"}},
		{"changed mirror pod is released, then recreated", func(p *corev1.Pod) {
			outdated(p)
			p.Finalizers = []string{podpatch.PreventDeletion}
		}, changed, []string{"patch/status", "delete", "create", "patch/status"}},
		{"external deletion does not release an owned pod", func(p *corev1.Pod) {
			deleted(p)
			p.Finalizers = []string{podpatch.PreventDeletion}
		}, testutil.Pod("a"), []string{"delete"}},
		{"graceful deletion of an owned pod is confirmed", deleted, testutil.Pod("a"), []string{"delete"}},
		{"terminating pod gets a status patch only", func(p *corev1.Pod) {
			outdated(p)
			deleted(p)
			p.DeletionGracePeriodSeconds = new(int64)
			p.Finalizers = []string{"f"}
		}, changed, []string{"patch/status"}},
		{"changed adopted pod gets a status patch only", func(p *corev1.Pod) { p.Annotations = nil }, changed, []string{"patch/status"}},
		{"foreign mirror pod gets a status patch only", func(p *corev1.Pod) { *p = *foreignMirrorPod("a") },
			testutil.Pod("a"), []string{"patch/status"}},
		{"pod of a former node is recreated", func(p *corev1.Pod) { p.OwnerReferences[0].UID = "former" },
			testutil.Pod("a"), []string{"delete", "create", "patch/status"}},
		{"graceful deletion of an adopted pod is confirmed", func(p *corev1.Pod) {
			deleted(p)
			p.Annotations = nil
		}, testutil.Pod("a"), []string{"delete"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base, _ := testReconciler(t, []*corev1.Pod{tt.pod})
			live := livePod(t, base, "a", true)
			tt.live(live)
			if _, got := syncOnce(t, "a", tt.pod, live); !slices.Equal(got, tt.want) {
				t.Errorf("actions = %v, want %v", got, tt.want)
			}
		})
	}
	t.Run("missing pod is created", func(t *testing.T) {
		if _, got := syncOnce(t, "a", testutil.Pod("a"), nil); !slices.Equal(got, []string{"create", "patch/status"}) {
			t.Errorf("actions = %v", got)
		}
	})
}

func TestSyncRemovedPod(t *testing.T) {
	base, _ := testReconciler(t, []*corev1.Pod{testutil.Pod("a")})
	confirmed := livePod(t, base, "a", true, "f")
	confirmed.DeletionTimestamp = &metav1.Time{}
	confirmed.DeletionGracePeriodSeconds = new(int64)
	held := confirmed.DeepCopy()
	held.Finalizers = []string{podpatch.PreventDeletion}

	tests := []struct {
		name string
		live *corev1.Pod
		want []string
	}{
		{"owned pod is deleted", livePod(t, base, "a", true), []string{"delete"}},
		{"deleted owned pod waits on other finalizers", confirmed, nil},
		{"deleted owned pod is released", held, []string{"patch/status", "delete"}},
		{"owned pod is released, then deleted", livePod(t, base, "a", true, podpatch.PreventDeletion), []string{"patch/status", "delete"}},
		{"adopted pod is kept Running", livePod(t, base, "a", false), []string{"patch/status"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, cs := testReconciler(t, nil, tt.live)
			if err := syncAll(context.Background(), r); err != nil {
				t.Fatal(err)
			}
			if got := verbs(cs); !slices.Equal(got, tt.want) {
				t.Errorf("actions = %v, want %v", got, tt.want)
			}
		})
	}
}

// syncAll syncs every pod once, as the heartbeat does.
func syncAll(ctx context.Context, r *Reconciler) error {
	r.enqueuePods()
	for r.podQueue.Len() > 0 {
		key, _ := r.podQueue.Get()
		if err := r.syncPod(ctx, key); err != nil {
			return err
		}
		r.podQueue.Done(key)
	}
	return nil
}

func TestRenewLease(t *testing.T) {
	ctx := context.Background()
	cs := fake.NewSimpleClientset()
	get := func() *coordinationv1.Lease {
		t.Helper()
		lease, err := cs.CoordinationV1().Leases(corev1.NamespaceNodeLease).Get(ctx, "n", metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return lease
	}
	// The second node replaces the first one under the same name.
	for _, uid := range []types.UID{"first", "second"} {
		node := testutil.Node()
		node.UID = uid
		if err := renewLease(ctx, cs, node); err != nil {
			t.Fatal(err)
		}
		lease := get()
		if h := lease.Spec.HolderIdentity; h == nil || *h != "n" {
			t.Errorf("holder = %v, want n", h)
		}
		if len(lease.OwnerReferences) != 1 || lease.OwnerReferences[0].UID != uid {
			t.Errorf("owners = %v, want the node %s", lease.OwnerReferences, uid)
		}
	}
}

// TestRestoreDeletesOwned checks that Restore deletes the objects that mimik8s
// created, and restores the ones that it adopted. A node that mimik8s created is
// cordoned and drained, not deleted.
func TestRestoreDeletesOwned(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		name    string
		adopted bool
	}{
		{name: "created node"},
		{name: "adopted node", adopted: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pods := []*corev1.Pod{testutil.Pod("a"), testutil.Pod("b")}
			base, _ := testReconciler(t, pods)
			r, cs := testReconciler(t, pods, livePod(t, base, "a", true, podpatch.PreventDeletion), livePod(t, base, "b", true, "f"), foreignMirrorPod("c"))
			r.node = nil
			if tt.adopted {
				if err := cs.Tracker().Add(testutil.Node()); err != nil {
					t.Fatal(err)
				}
				if err := cs.Tracker().Add(&coordinationv1.Lease{ObjectMeta: metav1.ObjectMeta{Name: "n", Namespace: corev1.NamespaceNodeLease}}); err != nil {
					t.Fatal(err)
				}
			}
			if err := r.syncNode(ctx, "n"); err != nil {
				t.Fatal(err)
			}
			if err := renewLease(ctx, cs, r.node); err != nil {
				t.Fatal(err)
			}
			cs.ClearActions()
			if err := r.Restore(ctx); err != nil {
				t.Fatal(err)
			}

			// The finalizer of mimik8s is removed first. The API server would hold b.
			// A created node is then drained: the mirror pod of another actor is kept.
			wantVerbs := []string{"list", "patch/status", "delete", "delete"}
			if !tt.adopted {
				wantVerbs = append(wantVerbs, "list")
			}
			if got := verbs(cs); !slices.Equal(got, wantVerbs) {
				t.Errorf("pod actions = %v, want %v", got, wantVerbs)
			}
			if getPod(t, cs, "a") != nil || getPod(t, cs, "c") == nil {
				t.Error("want the owned pod deleted, and the foreign one kept")
			}
			if p := getPod(t, cs, "c"); annotations.IsAdopted(p) || p.Status.Phase != corev1.PodPending {
				t.Errorf("foreign pod = %+v", p)
			}
			lease, err := cs.CoordinationV1().Leases(corev1.NamespaceNodeLease).Get(ctx, "n", metav1.GetOptions{})
			if apierrors.IsNotFound(err) == tt.adopted {
				t.Errorf("get lease: %v", err)
			}
			if err == nil && len(lease.Annotations) != 0 {
				t.Errorf("lease annotations = %v", lease.Annotations)
			}
			n := getNode(cs)
			if n == nil {
				t.Fatal("the node is gone")
			}
			if tt.adopted {
				if applied.Has(n) || n.Status.NodeInfo.KubeletVersion != "" || annotations.IsAdopted(n) {
					t.Errorf("node not restored: %+v", n)
				}
				if n.Spec.Unschedulable {
					t.Error("the adopted node is cordoned")
				}
			} else {
				if !n.Spec.Unschedulable {
					t.Error("the created node is not cordoned")
				}
				if applied.Has(n) || annotations.IsOwned(n) {
					t.Errorf("node not cleaned: %+v", n.Annotations)
				}
				if n.Status.NodeInfo.KubeletVersion == "" {
					t.Error("the status of the created node was wiped")
				}
			}
		})
	}
}

// TestRestoreCordonDenied checks that a refused cordon of a created node is
// reported.
func TestRestoreCordonDenied(t *testing.T) {
	ctx := context.Background()
	r, cs := testReconciler(t, nil)
	r.node = nil
	if err := r.syncNode(ctx, "n"); err != nil {
		t.Fatal(err)
	}
	cs.PrependReactor("patch", "nodes", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewForbidden(corev1.Resource("nodes"), "n", nil)
	})
	if err := r.Restore(ctx); err == nil {
		t.Error("Restore succeeded, want a forbidden error")
	}
}

func scheduledPod(name string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default", UID: "sched-uid"},
		Spec: corev1.PodSpec{
			NodeName:   "n",
			Containers: []corev1.Container{{Name: "c", Image: "nginx"}},
		},
		Status: corev1.PodStatus{Phase: corev1.PodPending},
	}
}

// foreignMirrorPod is a mirror pod that another actor created.
func foreignMirrorPod(name string) *corev1.Pod {
	p := scheduledPod(name)
	p.Annotations = map[string]string{annotations.Mirror: "other"}
	return p
}

func TestSyncUnmanagedPod(t *testing.T) {
	ctx := context.Background()

	tests := []struct {
		name string
		live func() *corev1.Pod
		want []string
	}{
		{"pending pod is reported Running", func() *corev1.Pod { return scheduledPod("s") },
			[]string{"patch/status"}},
		{"running pod is left alone", func() *corev1.Pod {
			p := scheduledPod("s")
			p.Status = podpatch.RunningAt(p, metav1.Now())
			return p
		}, nil},
		{"running pod with a changed image is re-asserted", func() *corev1.Pod {
			p := scheduledPod("s")
			p.Status = podpatch.RunningAt(p, metav1.Now())
			p.Spec.Containers[0].Image = "nginx:2"
			return p
		}, []string{"patch/status"}},
		{"graceful deletion is confirmed", func() *corev1.Pod {
			p := scheduledPod("s")
			p.DeletionTimestamp = &metav1.Time{}
			p.DeletionGracePeriodSeconds = new(int64(30))
			return p
		}, []string{"delete"}},
		{"confirmed deletion waits on finalizers", func() *corev1.Pod {
			p := scheduledPod("s")
			p.Finalizers = []string{"f"}
			p.DeletionTimestamp = &metav1.Time{}
			p.DeletionGracePeriodSeconds = new(int64)
			return p
		}, nil},
		{"failed pod is reported Running again", func() *corev1.Pod {
			p := scheduledPod("s")
			p.Status = podpatch.RunningAt(p, metav1.Now())
			p.Status.Phase = corev1.PodFailed
			return p
		}, []string{"patch/status"}},
		{"foreign mirror pod is reported Running", func() *corev1.Pod { return foreignMirrorPod("s") },
			[]string{"patch/status"}},
		{"pod that copies the owned annotation is not deleted", func() *corev1.Pod {
			p := scheduledPod("s")
			annotations.SetOwned(&p.ObjectMeta)
			return p
		}, []string{"patch/status"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, cs := testReconciler(t, nil, tt.live())
			if err := r.syncPod(ctx, "default/s"); err != nil {
				t.Fatal(err)
			}
			if got := verbs(cs); !slices.Equal(got, tt.want) {
				t.Errorf("actions = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestPodInSyncGetsNoPatch checks that the second sync of a manifest pod sends
// no patch, and that a new sync keeps the start time.
func TestPodInSyncGetsNoPatch(t *testing.T) {
	ctx := context.Background()
	pods := []*corev1.Pod{testutil.Pod("a")}
	r, cs := testReconciler(t, pods)
	if err := r.syncPod(ctx, "default/a"); err != nil {
		t.Fatal(err)
	}
	live := mustGetPod(t, cs, "a")
	past := metav1.Unix(1700000000, 0)
	live.Status = podpatch.RunningAt(live, past)

	r, cs = testReconciler(t, pods, live)
	if err := r.syncPod(ctx, "default/a"); err != nil {
		t.Fatal(err)
	}
	if got := verbs(cs); got != nil {
		t.Errorf("actions = %v, want none", got)
	}
}

// TestPodOfAnotherNodeIsNotPatched checks a MirrorPod whose name is taken by a
// pod of another node. Restore would not undo a change to that pod.
func TestPodOfAnotherNodeIsNotPatched(t *testing.T) {
	r, cs := testReconciler(t, []*corev1.Pod{testutil.Pod("a")})
	other := scheduledPod("a")
	other.Spec.NodeName = "other"
	if err := cs.Tracker().Add(other); err != nil {
		t.Fatal(err)
	}
	err := r.syncPod(context.Background(), "default/a")
	if err == nil || !strings.Contains(err.Error(), `"other"`) {
		t.Errorf("error = %v, want one that names the other node", err)
	}
	if got := verbs(cs); !slices.Equal(got, []string{"create", "get"}) {
		t.Errorf("actions = %v, want no patch", got)
	}
}
