package maintenance

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Only a maintenance owner's own marked interruption is handled as a
// timeout; a bare deadline from another step, or one joined to a fault, is not.
func TestMaintenanceObservationInterruptionRequiresOwnerMark(t *testing.T) {
	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	marked := MarkInterruption(expired, errors.Join(ErrRuntimeQuiescenceBusy, context.DeadlineExceeded))
	if reason, ok := MaintenanceObservationInterrupted(marked); !ok || reason != MaintenanceDeadlineReason {
		t.Fatalf("marked interruption = %q %t", reason, ok)
	}
	if reason, ok := MaintenanceObservationInterrupted(errors.Join(queueprotocol.ErrPrivateSupervisorMigrationRequired, marked)); !ok || reason != MaintenanceDeadlineReason {
		t.Fatalf("wrapped marked interruption = %q %t", reason, ok)
	}
	for name, err := range map[string]error{
		"bare deadline":       context.DeadlineExceeded,
		"marked with fault":   errors.Join(marked, os.ErrPermission),
		"marked with cleanup": errors.Join(marked, &taskdir.LifetimeOwnerCleanupError{}),
		"live context":        MarkInterruption(t.Context(), context.DeadlineExceeded),
	} {
		if _, ok := MaintenanceObservationInterrupted(err); ok {
			t.Fatalf("%s was handled as a maintenance timeout", name)
		}
	}
}

func TestMaintenanceObservationReservesReplyTime(t *testing.T) {
	for _, fixture := range []struct {
		remaining, reserve time.Duration
	}{
		{85 * time.Second, 5 * time.Second},
		{10 * time.Second, 2 * time.Second},
	} {
		deadline := time.Now().Add(fixture.remaining)
		parent, cancel := context.WithDeadline(t.Context(), deadline)
		observation, release := ObservationContext(parent)
		got, ok := observation.Deadline()
		release()
		cancel()
		if want := deadline.Add(-fixture.reserve); !ok || got.After(want.Add(50*time.Millisecond)) || got.Before(want.Add(-50*time.Millisecond)) {
			t.Fatalf("remaining %s: observation deadline %s, want about %s", fixture.remaining, got, want)
		}
	}
	observation, release := ObservationContext(t.Context())
	defer release()
	if _, ok := observation.Deadline(); ok {
		t.Fatal("observation without a caller deadline gained one")
	}
}

// An inner step's own timeout while the observation is still live is not
// this observation's interruption: it is never an unattributed retry.
func TestUnmarkedInnerDeadlineIsNotRetryableObservation(t *testing.T) {
	cause := MarkInterruption(t.Context(), context.DeadlineExceeded)
	if blocker := RuntimeMaintenanceBlocker(cause, false); blocker.ReasonCode == MaintenanceDeadlineReason || blocker.NextAction != "stop_and_report" {
		t.Fatalf("inner deadline became retryable observation: %+v", blocker)
	}
}
