package reconciler

import (
	"context"
	"fmt"
	"time"

	"github.com/fsnotify/fsnotify"
	"k8s.io/klog/v2"
)

const reloadDebounce = 300 * time.Millisecond

// watch reloads and applies the manifests each time a file in the directory
// changes.
func (r *Reconciler) watch(ctx context.Context, dir string) error {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return fmt.Errorf("watch %s: %w", dir, err)
	}
	defer func() { _ = w.Close() }()
	if err := w.Add(dir); err != nil {
		return fmt.Errorf("watch %s: %w", dir, err)
	}
	klog.Infof("Watching %s for manifest changes", dir)

	// Load the manifests once at startup: a file may have changed since the initial
	// load.
	timer := time.NewTimer(0)
	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-w.Events:
			if !ok {
				return nil
			}
			if ev.Op == fsnotify.Chmod {
				continue
			}
			klog.V(2).Infof("Manifest file event: %s", ev)
			timer.Reset(reloadDebounce)
		case err, ok := <-w.Errors:
			if !ok {
				return nil
			}
			klog.Errorf("watch %s: %v", dir, err)
		case <-timer.C:
			r.reload(dir)
		}
	}
}
