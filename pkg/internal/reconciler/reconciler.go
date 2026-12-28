// Package reconciler converges the cluster to the manifests.
package reconciler

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/errgroup"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/informers"
	"k8s.io/client-go/kubernetes"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"
	"k8s.io/klog/v2"

	"github.com/pviossat/mimik8s/pkg/internal/manifests"
	"github.com/pviossat/mimik8s/pkg/internal/nodepatch"
)

const (
	heartbeatInterval = 10 * time.Second

	// The delay before a failed sync is retried starts at retryBase and doubles
	// after each failure, up to retryMax.
	retryBase = 100 * time.Millisecond
	retryMax  = 10 * time.Second
)

// Reconciler syncs objects through two queues. The informers, the manifest
// watcher and the heartbeat only add keys to the queues. Each queue has one
// worker that makes the API calls, so an object is never synced concurrently,
// and a failed sync is retried. The node has its own queue, so that the pods
// never delay it.
type Reconciler struct {
	cs       kubernetes.Interface
	state    atomic.Pointer[manifests.Manifests]
	nodeName string
	port     int32
	asNode   bool // true if the credentials belong to the node, so that NodeRestriction applies

	informers []cache.SharedIndexInformer
	nodes     corelisters.NodeLister
	pods      corelisters.PodLister // pods bound to the node

	nodeQueue workqueue.TypedRateLimitingInterface[string]
	podQueue  workqueue.TypedRateLimitingInterface[string]

	warned sync.Map // warnings already logged for the current manifests

	progress progress

	// nodeSpec is the spec that was last applied to the node, or empty if it is
	// unknown. Only the node sync uses it.
	nodeSpec corev1.NodeSpec

	// nodeOwned reports whether mimik8s created the node. It stays true even if
	// another actor changes the Managed annotation. Only the node sync uses it.
	nodeOwned bool

	ready *bool // last logged readiness, nil before the first log. Only the heartbeat uses it.

	mu   sync.Mutex
	node *corev1.Node // last known node, used for the owner references
	beat metav1.Time
}

// New returns a reconciler that applies m. port is the port of the metrics
// endpoint, or 0 if there is none. asNode reports whether the credentials belong
// to the node.
func New(cs kubernetes.Interface, m *manifests.Manifests, port int32, asNode bool) *Reconciler {
	r := &Reconciler{
		cs:        cs,
		nodeName:  m.Node.Name,
		port:      port,
		asNode:    asNode,
		nodeQueue: newQueue(),
		podQueue:  newQueue(),
		beat:      metav1.Now(),
	}
	r.prepare(m, nil)
	r.state.Store(m)

	// A node is allowed to list and watch only with these field selectors.
	nodes := informers.NewSharedInformerFactoryWithOptions(cs, 0, selectFields("metadata.name", r.nodeName)).Core().V1().Nodes()
	pods := informers.NewSharedInformerFactoryWithOptions(cs, 0, selectFields("spec.nodeName", r.nodeName)).Core().V1().Pods()
	r.nodes, r.pods = nodes.Lister(), pods.Lister()
	r.informers = []cache.SharedIndexInformer{nodes.Informer(), pods.Informer()}
	return r
}

func newQueue() workqueue.TypedRateLimitingInterface[string] {
	return workqueue.NewTypedRateLimitingQueue(
		workqueue.NewTypedItemExponentialFailureRateLimiter[string](retryBase, retryMax))
}

func selectFields(key, value string) informers.SharedInformerOption {
	return informers.WithTweakListOptions(func(o *metav1.ListOptions) {
		o.FieldSelector = fields.OneTermEqualSelector(key, value).String()
	})
}

// Run creates the node, then keeps the cluster in sync with the manifests in
// dir until ctx is done. When it returns, all its API calls have finished.
func (r *Reconciler) Run(ctx context.Context, dir string) error {
	m := r.state.Load()
	r.progress.start(m.Hash, append(slices.Collect(maps.Keys(m.Desired)), r.nodeName))
	klog.Infof("manifests %s: loaded", m.Hash)

	// A failure of the first sync probably means that the configuration is wrong:
	// return the error instead of retrying.
	if err := r.syncNode(ctx, r.nodeName); err != nil {
		return err
	}

	g, ctx := errgroup.WithContext(ctx)
	g.Go(func() error { r.keepLease(ctx); return nil })
	g.Go(func() error { return r.watch(ctx, dir) })
	g.Go(func() error { return r.runSync(ctx) })
	return g.Wait()
}

func (r *Reconciler) runSync(ctx context.Context) error {
	var wg sync.WaitGroup
	defer wg.Wait()

	enqueue := func(q workqueue.TypedInterface[string]) cache.ResourceEventHandlerFuncs {
		add := func(obj any) {
			key, err := cache.DeletionHandlingMetaNamespaceKeyFunc(obj)
			if err != nil {
				klog.Errorf("read a watch event: %v", err)
				return
			}
			q.Add(key)
		}
		return cache.ResourceEventHandlerFuncs{
			AddFunc:    add,
			UpdateFunc: func(_, obj any) { add(obj) },
			DeleteFunc: add,
		}
	}
	synced := make([]cache.InformerSynced, len(r.informers))
	for i, q := range []workqueue.TypedInterface[string]{r.nodeQueue, r.podQueue} {
		if _, err := r.informers[i].AddEventHandler(enqueue(q)); err != nil {
			return fmt.Errorf("watch the cluster: %w", err)
		}
		synced[i] = r.informers[i].HasSynced
		wg.Go(func() { r.informers[i].Run(ctx.Done()) })
	}
	if !cache.WaitForCacheSync(ctx.Done(), synced...) {
		return nil
	}

	for key := range r.state.Load().Desired {
		ns, name := manifests.SplitPodKey(key)
		if _, err := r.pods.Pods(ns).Get(name); err == nil {
			klog.Infof("Pod %s exists, patching status", key)
		}
	}
	// The workers have not started, so the manifests cannot be reported as applied
	// before these pods are added.
	r.progress.add(r.podKeys())
	wg.Go(func() { r.work(ctx, r.nodeQueue, "node", r.syncNode) })
	wg.Go(func() { r.work(ctx, r.podQueue, "pod", r.syncPod) })
	r.heartbeat(ctx)
	return nil
}

// work syncs the keys of a queue, one at a time, until ctx is done.
func (r *Reconciler) work(ctx context.Context, q workqueue.TypedRateLimitingInterface[string], kind string, sync func(context.Context, string) error) {
	defer context.AfterFunc(ctx, q.ShutDown)()
	for {
		key, shutdown := q.Get()
		if shutdown || ctx.Err() != nil {
			return
		}
		klog.V(4).Infof("Syncing %s %s", kind, key)
		gen := r.progress.begin(key)
		err := sync(ctx, key)
		if ctx.Err() == nil {
			r.progress.end(kind, key, gen, err)
		}
		switch {
		case err == nil:
			q.Forget(key)
		case ctx.Err() == nil:
			klog.Errorf("sync %s %s: %v", kind, key, err)
			q.AddRateLimited(key)
		}
		q.Done(key)
	}
}

// heartbeat periodically refreshes the node conditions, and queues every object
// again in case an event was missed.
func (r *Reconciler) heartbeat(ctx context.Context) {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()
	for {
		r.mu.Lock()
		r.beat = metav1.Now()
		r.mu.Unlock()
		r.nodeQueue.Add(r.nodeName)
		r.enqueuePods()
		r.logReadiness()

		select {
		case <-ctx.Done():
			klog.Infof("stopping")
			return
		case <-ticker.C:
		}
	}
}

// logReadiness logs whether the node is ready, if this changed since the last
// call.
func (r *Reconciler) logReadiness() {
	node, err := r.nodes.Get(r.nodeName)
	ready := err == nil && nodepatch.IsReady(node)
	if r.ready != nil && *r.ready == ready {
		return
	}
	r.ready = &ready
	if ready {
		klog.Infof("Node %s is ready", r.nodeName)
	} else {
		klog.Warningf("Node %s is not ready", r.nodeName)
	}
}

func (r *Reconciler) enqueuePods() {
	for _, key := range r.podKeys() {
		r.podQueue.Add(key)
	}
}

// podKeys returns the keys of the pods in the manifests and of the pods on the
// node. A pod that is in both is listed twice.
func (r *Reconciler) podKeys() []string {
	keys := slices.Collect(maps.Keys(r.state.Load().Desired))
	for _, p := range r.Pods() {
		keys = append(keys, podKey(p))
	}
	return keys
}

// Pods returns the pods on the node. The caller must not modify them.
func (r *Reconciler) Pods() []*corev1.Pod {
	pods, err := r.pods.List(labels.Everything())
	if err != nil {
		// This is not expected: the lister reads from a local cache.
		klog.Errorf("list pods from cache: %v", err)
	}
	return pods
}

func (r *Reconciler) currentNode() *corev1.Node {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.node
}
