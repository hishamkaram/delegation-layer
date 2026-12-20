package cancelqueue

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
)

// The component owns the original store. Secondary stores and locks belong to
// the test step using them. Keep the component pinned until that step closes.
func (fixture Fixture) track(t *testing.T, release func() error) func() {
	t.Helper()
	done := make(chan struct{})
	fixture.owner.TrackPending(done)
	return func() {
		if err := release(); err != nil {
			t.Fatalf("retained cancellation fixture %s after cleanup failed: %v", fixture.root, err)
		}
		close(done)
	}
}

// HoldMaintenance keeps optional queue repair blocked during cancellation.
func (fixture Fixture) HoldMaintenance(t *testing.T) {
	t.Helper()
	maintenanceLease, err := filelease.OpenLockFile(filepath.Join(fixture.root, ".maintenance.lock"), filelease.LockLevelMaintenance)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fixture.track(t, maintenanceLease.Close))
	if err = maintenanceLease.LockSH(context.Background()); err != nil {
		t.Fatal(err)
	}
}
