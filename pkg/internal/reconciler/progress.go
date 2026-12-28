package reconciler

import (
	"sync"

	"k8s.io/klog/v2"
)

// progress tracks the syncs that a version of the manifests requires, and logs
// when the version is applied. Its messages start with "manifests <hash>:",
// like the messages about loading.
type progress struct {
	mu   sync.Mutex
	hash string
	gen  int
	// pending maps each queue key that must sync to the generation that requires
	// the sync. A sync that started in an earlier generation does not count,
	// because it may have used the previous manifests.
	pending map[string]int
	held    map[string]string // reason why a successful sync has not converged, by key
	logged  map[string]string
}

// start begins to track a new version. The version is applied when the given
// keys, and the keys still pending from the previous version, have synced. done
// reports whether there is nothing to wait for. Call start after the new
// manifests are stored and before the keys are queued.
func (p *progress) start(hash string, keys []string) (done bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.hash = hash
	p.logged = map[string]string{}
	p.addLocked(keys)
	return len(p.pending) == 0
}

func (p *progress) add(keys []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.addLocked(keys)
}

func (p *progress) addLocked(keys []string) {
	if p.pending == nil {
		p.pending = map[string]int{}
	}
	p.gen++
	for _, key := range keys {
		p.pending[key] = p.gen
	}
}

// begin must be called before the sync of a key. Pass the returned generation
// to end.
func (p *progress) begin(key string) (gen int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.held, key)
	return p.gen
}

// hold records that the current sync of a key succeeds, but that the object has
// not converged yet. A later event queues the key again.
func (p *progress) hold(key, reason string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.held == nil {
		p.held = map[string]string{}
	}
	p.held[key] = reason
}

func (p *progress) end(kind, key string, gen int, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	need, ok := p.pending[key]
	if !ok || gen < need {
		return
	}
	reason, action := p.held[key], "waiting"
	if err != nil {
		reason, action = err.Error(), "retrying"
	}
	if reason != "" {
		if p.logged[key] != reason {
			p.logged[key] = reason
			klog.Warningf("manifests %s: not applied yet, %s: %s %s: %s", p.hash, action, kind, key, reason)
		}
		return
	}
	delete(p.pending, key)
	if len(p.pending) == 0 {
		klog.Infof("manifests %s: applied", p.hash)
	}
}
