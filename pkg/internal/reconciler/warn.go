package reconciler

import (
	"fmt"

	"k8s.io/klog/v2"

	"github.com/pviossat/mimik8s/pkg/internal/annotations"
)

func (r *Reconciler) warnLostRecord(object string) {
	r.warnOnce(fmt.Sprintf("%s: the annotation %s is missing or broken, so what mimik8s changed before cannot be restored", object, annotations.Applied))
}

// warnOnce logs a warning, unless it was already logged for the current
// manifests.
func (r *Reconciler) warnOnce(msg string) {
	if _, dup := r.warned.LoadOrStore(msg, true); !dup {
		klog.Warningf("%s", msg)
	}
}
