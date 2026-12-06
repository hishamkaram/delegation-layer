package supervisor

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// The reported blocker must name a resource only for that resource's own
// evidence: an interruption blames none and never displaces a real fault.
func TestRuntimeObservationInterruptionBlamesNoResourceAndKeepsFaults(t *testing.T) {
	fault := &RuntimeMaintenanceError{Kind: "task", ID: strings.Repeat("a", 32), Cause: os.ErrPermission}
	busy := &RuntimeMaintenanceError{Kind: "task", ID: strings.Repeat("b", 32), Cause: errors.Join(ErrRuntimeQuiescenceBusy, task.ErrLockBusy)}
	for _, fixture := range []struct {
		name         string
		observations []error
		kind, taskID string
		reason, next string
	}{
		{"deadline alone", []error{context.DeadlineExceeded}, "observation", "", MaintenanceDeadlineReason, "retry_later"},
		{"busy then deadline", []error{busy, context.DeadlineExceeded}, "observation", "", MaintenanceDeadlineReason, "retry_later"},
		{"fault then deadline", []error{fault, context.DeadlineExceeded}, "task", fault.ID, "runtime_evidence_unreadable", "stop_and_report"},
		{"deadline then fault", []error{context.DeadlineExceeded, fault}, "task", fault.ID, "runtime_evidence_unreadable", "stop_and_report"},
		{"canceled", []error{busy, context.Canceled}, "observation", "", MaintenanceCanceledReason, "stop_and_report"},
		{"migration wrapper", []error{errors.Join(pueue.ErrPrivateSupervisorMigrationRequired, context.DeadlineExceeded)}, "observation", "", MaintenanceDeadlineReason, "retry_later"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			var joined error
			for _, observation := range fixture.observations {
				joined = joinRuntimeObservation(joined, observation)
			}
			expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
			defer cancel()
			if errors.Is(joined, context.Canceled) {
				var cancelObservation context.CancelFunc
				expired, cancelObservation = context.WithCancel(t.Context())
				cancelObservation()
			}
			joined = markMaintenanceInterruption(expired, joined)
			blocker := runtimeMaintenanceBlocker(joined, false)
			if blocker.Kind != fixture.kind || blocker.TaskID != fixture.taskID || blocker.ReasonCode != fixture.reason || blocker.NextAction != fixture.next {
				t.Fatalf("blocker = %+v", blocker)
			}
			for _, observation := range fixture.observations {
				if !errors.Is(joined, observation) {
					t.Fatalf("joined observation lost %v", observation)
				}
			}
		})
	}
}

// Regression: an expired observation used to fail every remaining task with
// a bare deadline and blame the last one with stop_and_report.
func TestRuntimeCandidatesStopAtExpiredObservationWithoutBlame(t *testing.T) {
	f := newCustodyCleanupFixture(t)
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	candidates := runtimeCandidates{tasks: []string{strings.Repeat("a", 32), strings.Repeat("b", 32)}}
	err := inspectRuntimeCandidates(ctx, f.store, candidates, false, f.supervisor, nil, recordClosure)
	var resource *RuntimeMaintenanceError
	if !errors.Is(err, context.DeadlineExceeded) || errors.As(err, &resource) {
		t.Fatalf("expired observation = %v", err)
	}
	if reason, interrupted := MaintenanceInterruption(err); !interrupted || reason != MaintenanceDeadlineReason {
		t.Fatalf("expired observation classified as %q %t", reason, interrupted)
	}
}

// Only a maintenance owner's own marked interruption is handled as a
// timeout; a bare deadline from another step, or one joined to a fault, is not.
func TestMaintenanceObservationInterruptionRequiresOwnerMark(t *testing.T) {
	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	marked := markMaintenanceInterruption(expired, errors.Join(ErrRuntimeQuiescenceBusy, context.DeadlineExceeded))
	if reason, ok := MaintenanceObservationInterrupted(marked); !ok || reason != MaintenanceDeadlineReason {
		t.Fatalf("marked interruption = %q %t", reason, ok)
	}
	if reason, ok := MaintenanceObservationInterrupted(errors.Join(pueue.ErrPrivateSupervisorMigrationRequired, marked)); !ok || reason != MaintenanceDeadlineReason {
		t.Fatalf("wrapped marked interruption = %q %t", reason, ok)
	}
	for name, err := range map[string]error{
		"bare deadline":       context.DeadlineExceeded,
		"marked with fault":   errors.Join(marked, os.ErrPermission),
		"marked with cleanup": errors.Join(marked, &taskdir.LifetimeOwnerCleanupError{}),
		"live context":        markMaintenanceInterruption(t.Context(), context.DeadlineExceeded),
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
		observation, release := maintenanceObservationContext(parent)
		got, ok := observation.Deadline()
		release()
		cancel()
		if want := deadline.Add(-fixture.reserve); !ok || got.After(want.Add(50*time.Millisecond)) || got.Before(want.Add(-50*time.Millisecond)) {
			t.Fatalf("remaining %s: observation deadline %s, want about %s", fixture.remaining, got, want)
		}
	}
	observation, release := maintenanceObservationContext(t.Context())
	defer release()
	if _, ok := observation.Deadline(); ok {
		t.Fatal("observation without a caller deadline gained one")
	}
}

// An inner step's own timeout while the observation is still live is not
// this observation's interruption: it is never an unattributed retry.
func TestUnmarkedInnerDeadlineIsNotRetryableObservation(t *testing.T) {
	cause := markMaintenanceInterruption(t.Context(), context.DeadlineExceeded)
	if blocker := runtimeMaintenanceBlocker(cause, false); blocker.ReasonCode == MaintenanceDeadlineReason || blocker.NextAction != "stop_and_report" {
		t.Fatalf("inner deadline became retryable observation: %+v", blocker)
	}
}
