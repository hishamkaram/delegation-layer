package staged_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionpoll"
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
	t.Run("already queued", func(t *testing.T) { recoverReceiptedRow(t, cleanRace) })
	t.Run("status fault then retry", func(t *testing.T) { recoverReceiptedRow(t, malformedRevalidation) })
	t.Run("transient readback then retry", func(t *testing.T) { recoverReceiptedRow(t, transientReadback) })
}

type statusFault uint8

const (
	cleanRace statusFault = iota
	malformedRevalidation
	transientReadback
)

func recoverReceiptedRow(t *testing.T, fault statusFault) {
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

	race := queueRace{path: filepath.Join(store.Root, ".supervisor", "terminal-event-status.json"), fault: fault}
	client, _, _ := supervisorfixture.NewTerminalEventInspectionSupervisorWithObserver(t, store, terminal.TerminalEvidence{}, nil, race.observer(t))
	operation := pollfixture.NewInspectionPollTestOperation(t, store, client)
	deadline := operation.Deadline()
	ctx, cancel := context.WithDeadline(t.Context(), deadline)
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
	wantStatuses := int32(3)
	switch fault {
	case cleanRace:
		// The third status is the lease-protected readback.
	case malformedRevalidation:
		_, failure := reconcile()
		race.requireRefusal(t, commits, failure)
	case transientReadback:
		// The third status failed. Only the poller's next call may accept.
		failed, failure := reconcile()
		race.requireRetry(t, failed, commits, failure)
		if err = os.Remove(race.path + ".exit"); err != nil {
			t.Fatal(err)
		}
		wantStatuses = 4
	}
	current, err := reconcile()
	race.requireAcceptance(t, current, err, commits, wantStatuses)
	if !operation.Deadline().Equal(deadline) {
		t.Fatalf("admission deadline changed from %v to %v", deadline, operation.Deadline())
	}
}

func (r *queueRace) requireAcceptance(t *testing.T, current queueobservation.InspectionObservation, err error, commits int, wantStatuses int32) {
	t.Helper()
	if err != nil || !current.Matched || current.Job.ID != 7 || current.Job.State != protocol.StateQueued ||
		r.completed.Load() != wantStatuses || commits != 1 || r.mutations.Load() != 0 {
		t.Fatalf("queued recovery=%+v err=%v statuses=%d commits=%d mutations=%d", current, err, r.completed.Load(), commits, r.mutations.Load())
	}
}

type queueRace struct {
	path                 string
	fault                statusFault
	queued               []byte
	armed                atomic.Bool
	readbackPID          atomic.Int64
	completed, mutations atomic.Int32
}

func (r *queueRace) requireRetry(t *testing.T, failed queueobservation.InspectionObservation, commits int, failure error) {
	t.Helper()
	if r.completed.Load() != 3 || commits != 0 || r.mutations.Load() != 0 || failed.Matched || failed.Pending != nil {
		t.Fatalf("failed readback=%+v statuses=%d commits=%d mutations=%d err=%v", failed, r.completed.Load(), commits, r.mutations.Load(), failure)
	}
	causeassert.Require(t, "failed readback", failure, protocol.ErrUnknown, commandstatus.ErrStatusOperational, commandstatus.ErrStatusTransient)
	var exit *exec.ExitError
	if !errors.As(failure, &exit) || !exit.Exited() || exit.ExitCode() != 23 || int64(exit.Pid()) != r.readbackPID.Load() {
		t.Fatalf("missing original completed status exit: %v", failure)
	}
	retry, classified := inspectionpoll.Classify(failed, failure)
	if !retry {
		t.Fatalf("clean transient readback stopped polling: %v", classified)
	}
	causeassert.Require(t, "poll retry", inspectionpoll.RetryCause(classified), exit, protocol.ErrUnknown, commandstatus.ErrStatusTransient)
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
		if n == 3 {
			r.readbackPID.Store(int64(event.PID))
		}
		if n <= 2 {
			if err := r.advance(n); err != nil {
				t.Error(err)
			}
		}
	}
}

func (r *queueRace) advance(completed int32) error {
	if completed == 2 && r.fault == transientReadback {
		return os.WriteFile(r.path+".exit", nil, 0o600)
	}
	if completed == 1 && r.fault == malformedRevalidation {
		return os.WriteFile(r.path, []byte("{"), 0o600)
	}
	return os.WriteFile(r.path, r.queued, 0o600)
}
