package staged_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	"github.com/hishamkaram/delegation-layer/internal/admission/terminal"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/supervisorfixture"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
	"github.com/hishamkaram/delegation-layer/internal/testutil/socketfixture"
)

func TestAuxiliaryRecoveryRequiresCleanQueueRace(t *testing.T) {
	t.Run("already queued", func(t *testing.T) { recoverReceiptedRow(t, false) })
	t.Run("status fault then retry", func(t *testing.T) { recoverReceiptedRow(t, true) })
}

func recoverReceiptedRow(t *testing.T, failStatus bool) {
	t.Helper()
	store, err := taskdir.InitStore(socketfixture.TempRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})

	race := queueRace{path: filepath.Join(store.Root, ".supervisor", "terminal-event-status.json"), failStatus: failStatus}
	client, _, _ := supervisorfixture.NewTerminalEventInspectionSupervisorWithObserver(t, store, terminal.TerminalEvidence{}, nil, race.observer(t))
	operation := pollfixture.NewInspectionPollTestOperation(t, store, client)
	ctx, cancel := context.WithDeadline(t.Context(), operation.Deadline())
	defer cancel()
	race.prepare(t, ctx, operation)
	commits := 0
	commit := func(current queueobservation.InspectionObservation) error {
		commits++
		if !current.Matched || current.Job.State != protocol.StateQueued || current.Job.ID != 7 {
			t.Errorf("accepted wrong observation %+v", current)
		}
		return inspectionqueue.RequireInspectionReceipt(ctx, operation, current.Job.ID)
	}
	reconcile := func() (queueobservation.InspectionObservation, error) {
		return inspectionqueue.Reconcile(ctx, operation, client, operation.Request().SupervisorIdentity(), commit, func(err error) { t.Error(err) })
	}
	if failStatus {
		_, failure := reconcile()
		race.requireRefusal(t, commits, failure)
	}
	// On a clean race the third status is the lease-protected readback.
	// After a fault only a new caller may make that observation.
	current, err := reconcile()
	if err != nil || !current.Matched || current.Job.ID != 7 || current.Job.State != protocol.StateQueued ||
		race.completed.Load() != 3 || commits != 1 || race.mutations.Load() != 0 {
		t.Fatalf("queued recovery=%+v err=%v statuses=%d commits=%d mutations=%d", current, err, race.completed.Load(), commits, race.mutations.Load())
	}
}

type queueRace struct {
	path                 string
	failStatus           bool
	queued               []byte
	armed                atomic.Bool
	completed, mutations atomic.Int32
}

func (r *queueRace) requireRefusal(t *testing.T, commits int, failure error) {
	t.Helper()
	if r.completed.Load() != 2 || commits != 0 || r.mutations.Load() != 0 {
		t.Errorf("failed recovery repeated work: statuses=%d commits=%d mutations=%d err=%v", r.completed.Load(), commits, r.mutations.Load(), failure)
	}
	causeassert.Require(t, "failed revalidation", failure, protocol.ErrUnknown, commandstatus.ErrStatusOperational)
	var syntax *json.SyntaxError
	if !errors.As(failure, &syntax) {
		t.Fatalf("original status parse failure missing: %v", failure)
	}
}

func (r *queueRace) prepare(t *testing.T, ctx context.Context, operation *inspectionop.Operation) {
	t.Helper()
	claim, err := operation.ClaimSubmissionContext(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err = claim.ConsumeInspectionSubmission(); err != nil {
		t.Fatal(err)
	}
	if err = operation.RecordReceiptContext(ctx, 7); err != nil {
		t.Fatal(err)
	}
	pollfixture.WriteInspectionPollTestState(t, r.path, operation, map[string]any{
		"Queued": map[string]any{"enqueued_at": pollfixture.InspectionPollStamp},
	})
	r.queued, err = os.ReadFile(r.path)
	if err != nil {
		t.Fatal(err)
	}
	pollfixture.WriteInspectionPollTestState(t, r.path, operation, map[string]any{
		"Stashed": map[string]any{"enqueue_at": nil},
	})
	r.armed.Store(true)
}

// Keep setup commands separate. Change the supervisor response only once
// the initial Stashed snapshot has been captured and its process reaped.
func (r *queueRace) observer(t *testing.T) func(protocol.CommandEvent) {
	return func(event protocol.CommandEvent) {
		if !r.armed.Load() {
			return
		}
		if event.Stage == "entry" && (slices.Contains(event.Argv, "add") || slices.Contains(event.Argv, "enqueue")) {
			r.mutations.Add(1)
		}
		if event.Stage != "completed" || !slices.Contains(event.Argv, "status") {
			return
		}
		n := r.completed.Add(1)
		if n > 2 {
			return
		}
		next := r.queued
		if n == 1 && r.failStatus {
			next = []byte("{")
		}
		if writeErr := os.WriteFile(r.path, next, 0o600); writeErr != nil {
			t.Error(writeErr)
		}
	}
}
