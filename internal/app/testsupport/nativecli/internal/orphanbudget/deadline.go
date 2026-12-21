package orphanbudget

import (
	"context"
	"errors"
	"testing"
	"time"
)

// Reserve the existing fault cleanup (60s), generic cleanup (90s), isolated
// compiler/protocol drain (40s), and 50s margin before the suite watchdog.
const runtimeRestartOrphanCleanupReserve = 4 * time.Minute

func WorkContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	suiteDeadline, _ := t.Deadline()
	deadline, err := runtimeRestartOrphanWorkDeadline(time.Now(), suiteDeadline)
	if err != nil {
		t.Fatal(err) // No fixture directory, build or native process exists yet.
	}
	return context.WithDeadline(t.Context(), deadline)
}

func runtimeRestartOrphanWorkDeadline(now, suiteDeadline time.Time) (time.Time, error) {
	deadline := now.Add(4 * time.Minute)
	if !suiteDeadline.IsZero() {
		latestWork := suiteDeadline.Add(-runtimeRestartOrphanCleanupReserve)
		if !latestWork.After(now) {
			return time.Time{}, errors.New("runtime restart orphan verification has no work allowance after reserving fixture cleanup and compiler drain")
		}
		if latestWork.Before(deadline) {
			deadline = latestWork
		}
	}
	return deadline, nil
}
