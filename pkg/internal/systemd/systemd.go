// Package systemd stops and starts units of the local systemd.
package systemd

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"time"

	"k8s.io/klog/v2"
)

// systemd kills a unit that does not stop after 90 seconds by default, so wait longer.
const timeout = 2 * time.Minute

// Stop stops the unit, and returns once it has stopped. A unit that does not run
// is not an error.
func Stop(unit string) error {
	if err := systemctl("stop", unit); err != nil {
		return err
	}
	klog.Infof("Unit %s stopped", unit)
	return nil
}

// Start starts the unit. A unit that already runs is not an error.
func Start(unit string) error {
	if err := systemctl("start", unit); err != nil {
		return err
	}
	klog.Infof("Unit %s started", unit)
	return nil
}

func systemctl(verb, unit string) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", verb, "--", unit).CombinedOutput() //nolint:gosec // The unit is a flag, and no shell reads it.
	if err != nil {
		return fmt.Errorf("systemctl %s %s: %w: %s", verb, unit, err, bytes.TrimSpace(out))
	}
	return nil
}
