package quiescence

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorrowfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/rowfixture"
	maintenancepolicy "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence/internal/inventory"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scanread"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// The reported blocker must name a resource only for that resource's own
// evidence: an interruption blames none and never displaces a real fault.
func TestRuntimeObservationInterruptionBlamesNoResourceAndKeepsFaults(t *testing.T) {
	fault := &maintenancepolicy.RuntimeMaintenanceError{Kind: "task", ID: strings.Repeat("a", 32), Cause: os.ErrPermission}
	busy := &maintenancepolicy.RuntimeMaintenanceError{Kind: "task", ID: strings.Repeat("b", 32), Cause: errors.Join(maintenancepolicy.ErrRuntimeQuiescenceBusy, task.ErrLockBusy)}
	for _, fixture := range []struct {
		name         string
		observations []error
		kind, taskID string
		reason, next string
	}{
		{"deadline alone", []error{context.DeadlineExceeded}, "observation", "", maintenancepolicy.MaintenanceDeadlineReason, "retry_later"},
		{"busy then deadline", []error{busy, context.DeadlineExceeded}, "observation", "", maintenancepolicy.MaintenanceDeadlineReason, "retry_later"},
		{"fault then deadline", []error{fault, context.DeadlineExceeded}, "task", fault.ID, "runtime_evidence_unreadable", "stop_and_report"},
		{"deadline then fault", []error{context.DeadlineExceeded, fault}, "task", fault.ID, "runtime_evidence_unreadable", "stop_and_report"},
		{"canceled", []error{busy, context.Canceled}, "observation", "", maintenancepolicy.MaintenanceCanceledReason, "stop_and_report"},
		{"migration wrapper", []error{errors.Join(queueprotocol.ErrPrivateSupervisorMigrationRequired, context.DeadlineExceeded)}, "observation", "", maintenancepolicy.MaintenanceDeadlineReason, "retry_later"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			var joined error
			for _, observation := range fixture.observations {
				joined = JoinRuntimeObservation(joined, observation)
			}
			expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
			defer cancel()
			if errors.Is(joined, context.Canceled) {
				var cancelObservation context.CancelFunc
				expired, cancelObservation = context.WithCancel(t.Context())
				cancelObservation()
			}
			joined = maintenancepolicy.MarkInterruption(expired, joined)
			blocker := maintenancepolicy.RuntimeMaintenanceBlocker(joined, false)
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
	f := supervisorrowfixture.NewCustodyCleanupFixture(t)
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	candidates := inventory.List{Tasks: []string{strings.Repeat("a", 32), strings.Repeat("b", 32)}}
	err := inspectRuntimeCandidates(ctx, f.Store, candidates, false, f.Supervisor, nil, scanread.Record)
	var resource *maintenancepolicy.RuntimeMaintenanceError
	if !errors.Is(err, context.DeadlineExceeded) || errors.As(err, &resource) {
		t.Fatalf("expired observation = %v", err)
	}
	if reason, interrupted := maintenancepolicy.MaintenanceInterruption(err); !interrupted || reason != maintenancepolicy.MaintenanceDeadlineReason {
		t.Fatalf("expired observation classified as %q %t", reason, interrupted)
	}
}
