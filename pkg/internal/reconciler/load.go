package reconciler

import (
	"errors"
	"slices"
	"strings"

	"k8s.io/klog/v2"

	"github.com/pviossat/mimik8s/pkg/internal/manifests"
)

// Manifests returns the current manifests. The file watcher replaces them, so
// use one snapshot for each operation. The caller must not modify them.
func (r *Reconciler) Manifests() *manifests.Manifests { return r.state.Load() }

func (r *Reconciler) reload(dir string) {
	klog.V(2).Infof("Loading the manifests of %s", dir)
	former := r.state.Load()
	m, err := manifests.Load(dir)
	if err == nil {
		r.prepare(m, former)
		err = r.apply(m)
	}
	if err != nil {
		LogLoadError(err, former.Hash)
	}
}

// prepare removes what the credentials do not allow to apply from newly loaded
// manifests, and logs the warnings that former did not have. former is nil at
// startup.
func (r *Reconciler) prepare(m, former *manifests.Manifests) {
	if former == nil {
		former = &manifests.Manifests{}
	}
	if m.Hash != former.Hash {
		logWarnings(m)
	}
	if !r.asNode {
		return
	}
	m.DropRestrictedLabels()
	if len(m.DroppedLabels) > 0 && !slices.Equal(m.DroppedLabels, former.DroppedLabels) {
		klog.Warningf("node %s: labels %v are not applied, a node may not set them on itself", m.Node.Name, m.DroppedLabels)
	}
}

// LogLoadError logs why the manifests could not be loaded. If there are several
// errors, it logs one line for each error, then a summary. keeping is the hash
// of the version that stays in use, or empty if there is none.
func LogLoadError(err error, keeping string) {
	kept := ""
	if keeping != "" {
		kept = ", keeping " + keeping
	}
	var invalid *manifests.InvalidError
	if !errors.As(err, &invalid) {
		klog.Errorf("manifests: rejected%s: %v", kept, err)
		return
	}
	if len(invalid.Issues) == 1 {
		klog.Errorf("manifests %s: rejected%s: %s", invalid.Hash, kept, oneLine(invalid.Issues[0].String()))
		return
	}
	for _, issue := range invalid.Issues {
		klog.Errorf("manifests %s: error: %s", invalid.Hash, oneLine(issue.String()))
	}
	klog.Errorf("manifests %s: rejected%s: %d errors", invalid.Hash, kept, len(invalid.Issues))
}

func logWarnings(m *manifests.Manifests) {
	for _, w := range m.Warnings {
		klog.Warningf("manifests %s: warning: %s", m.Hash, oneLine(w.String()))
	}
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
