package lifetimelease

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

func TestFailedAcquisitionClosesControlAndReleasesPartialLease(t *testing.T) {
	t.Run("no lease", func(t *testing.T) { failedAcquisition(t, false, nil) })
	t.Run("pending lease", func(t *testing.T) { failedAcquisition(t, false, errors.New("maintenance unlock")) })
	t.Run("inspection pending lease", func(t *testing.T) { failedAcquisition(t, true, errors.New("maintenance unlock")) })
}

func failedAcquisition(t *testing.T, projection bool, unlock error) {
	t.Helper()
	store := inspection.NewInspectionStore(t)
	var control *taskdir.ControlDir
	var err error
	if projection {
		control, err = store.OpenInspectionContext(t.Context(), strings.Repeat("a", 32), true)
	} else {
		control, err = store.OpenInfrastructureContext(t.Context(), true)
	}
	if err != nil {
		t.Fatal(err)
	}
	var lease *taskdir.LifetimeOwnerLease
	t.Cleanup(func() {
		store.SetFaultInjector(nil)
		if closeErr := errors.Join(lease.Release(), control.Close()); closeErr != nil {
			t.Error(closeErr)
		}
	})
	reject := errors.New("owner acquisition")
	t.Run("acquire", func(t *testing.T) {
		store.SetFaultInjector(&faultfixture.Acquisition{Reject: reject, Unlock: unlock})
		var cause error
		lease, _, cause = acquire(t, store, control)
		if !errors.Is(cause, reject) || (unlock != nil && !errors.Is(cause, unlock)) {
			t.Fatalf("acquisition did not reach the intended fault: %v", cause)
		}
		if lease.CleanupPending() != (unlock != nil) {
			t.Fatalf("unexpected initial cleanup state: %v", cause)
		}
	})
	if lease.CleanupPending() {
		t.Error("failed acquisition left a partial lease held")
	}
	reopened, probeErr := control.TryAcquireLifetimeOwnerContext(t.Context())
	if closeErr := reopened.Release(); closeErr != nil {
		t.Error(closeErr)
	}
	if !taskdir.ControlDirClosed(probeErr) {
		t.Errorf("failed acquisition left control open: %v", probeErr)
	}
}
