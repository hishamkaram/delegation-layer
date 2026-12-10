package journal

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"golang.org/x/sys/unix"
)

var refusalPredecessorID = strings.Repeat("b", 32)

// continuationRefusalOperation opens a started journal for a prospective
// noninteractive exact-session continuation of refusalPredecessorID.
func continuationRefusalOperation(t *testing.T, configure func(*task.TaskRecord)) *Operation {
	t.Helper()
	store, request, binding := inspectionFixture(t)
	request.PriorSession = &task.PriorSession{Provider: request.Provider, ConversationID: "session-1", PredecessorTaskID: refusalPredecessorID}
	if configure != nil {
		configure(&request)
	}
	op, err := OpenOperation(store, request, binding, time.Unix(100, 0))
	mustInspection(t, err)
	t.Cleanup(func() { mustInspection(t, op.Close()) })
	permit, err := op.ClaimStart(time.Unix(101, 0))
	mustInspection(t, err)
	mustInspection(t, permit.Consume())
	mustInspection(t, op.RecordReceipt(42))
	return op
}

func TestPredecessorRefusalIsAuthoritativeOnlyBesideCompletedUnavailableResult(t *testing.T) {
	op := continuationRefusalOperation(t, nil)
	refusal, err := op.ReadPredecessorRefusalContext(t.Context())
	if err != nil || refusal != nil {
		t.Fatalf("refusal before completion = %+v, %v; want none", refusal, err)
	}
	mustInspection(t, op.CompletePredecessorRefusalContext(t.Context(), time.Unix(102, 0)))

	refusal, err = op.ReadPredecessorRefusalContext(t.Context())
	mustInspection(t, err)
	want := contract.RefusalRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: op.Digest(), Reason: contract.RefusalPredecessorPruned, PredecessorTaskID: refusalPredecessorID}
	if refusal == nil || *refusal != want {
		t.Fatalf("refusal = %+v, want %+v", refusal, want)
	}
	// The result vocabulary and completion classification are unchanged, so
	// every existing reader sees an ordinary unavailable inspection.
	result, completion, err := op.ReadCompleted()
	mustInspection(t, err)
	if result.Reason != ResultUnavailable || len(result.Facts) != 0 || completion.NativeExit != "unavailable" {
		t.Fatalf("completed pair = %+v / %+v, want ordinary unavailable", result, completion)
	}
	if err = op.RecordWorkerSuccess(42); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("refused inspection promoted by worker success: %v", err)
	}
	// Replaying the same refusal completion is create-once idempotent.
	mustInspection(t, op.CompletePredecessorRefusalContext(t.Context(), time.Unix(102, 0)))
}

func TestOrdinaryUnavailableCompletionRecordsNoRefusal(t *testing.T) {
	op := continuationRefusalOperation(t, nil)
	mustInspection(t, op.Complete(ResultUnavailable, nil, time.Unix(102, 0)))
	refusal, err := op.ReadPredecessorRefusalContext(t.Context())
	if err != nil || refusal != nil {
		t.Fatalf("ordinary unavailable refusal = %+v, %v; want none", refusal, err)
	}
	// The refusal cannot be attached after the inspection already completed
	// with a different (ordinary) result: the completion pair would differ.
	if err = op.CompletePredecessorRefusalContext(t.Context(), time.Unix(103, 0)); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("refusal attached to an already completed ordinary inspection: %v", err)
	}
	if refusal, err = op.ReadPredecessorRefusalContext(t.Context()); err != nil || refusal != nil {
		t.Fatalf("late refusal persisted = %+v, %v", refusal, err)
	}
}

func TestPredecessorRefusalWithoutCompletedPairIsEvidenceFault(t *testing.T) {
	op := continuationRefusalOperation(t, nil)
	record := contract.RefusalRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: op.Digest(), Reason: contract.RefusalPredecessorPruned, PredecessorTaskID: refusalPredecessorID}
	if _, err := op.control.Put(refusalRecordName, record); err != nil {
		t.Fatal(err)
	}
	refusal, err := op.ReadPredecessorRefusalContext(t.Context())
	if refusal != nil || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("orphan refusal = %+v, %v; want evidence fault", refusal, err)
	}
}

func TestPredecessorRefusalForAnotherPredecessorIsEvidenceFault(t *testing.T) {
	op := continuationRefusalOperation(t, nil)
	mustInspection(t, op.Complete(ResultUnavailable, nil, time.Unix(102, 0)))
	record := contract.RefusalRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: op.Digest(), Reason: contract.RefusalPredecessorPruned, PredecessorTaskID: strings.Repeat("c", 32)}
	if _, err := op.control.Put(refusalRecordName, record); err != nil {
		t.Fatal(err)
	}
	refusal, err := op.ReadPredecessorRefusalContext(t.Context())
	if refusal != nil || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("mismatched refusal = %+v, %v; want evidence fault", refusal, err)
	}
}

func TestPredecessorRefusalRequiresNoninteractiveContinuationAndOpenDeadline(t *testing.T) {
	plain := evidenceOperation(t)
	permit, err := plain.ClaimStart(time.Unix(101, 0))
	mustInspection(t, err)
	mustInspection(t, permit.Consume())
	if err = plain.CompletePredecessorRefusalContext(t.Context(), time.Unix(102, 0)); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("fresh request refusal = %v, want evidence fault", err)
	}

	interactive := continuationRefusalOperation(t, func(request *task.TaskRecord) { request.RequestedConfig.Interactive = true })
	if err = interactive.CompletePredecessorRefusalContext(t.Context(), time.Unix(102, 0)); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("interactive refusal = %v, want evidence fault", err)
	}

	expired := continuationRefusalOperation(t, nil)
	if err = expired.CompletePredecessorRefusalContext(t.Context(), expired.Deadline().Add(time.Second)); !errors.Is(err, contract.ErrAdmissionExpired) {
		t.Fatalf("expired refusal = %v, want admission expired", err)
	}
	if _, _, err = expired.ReadCompleted(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired refusal published a result: %v", err)
	}
}

// refusalUnlockFault fails the next release of the inspection operation lock
// once, as a transient native unlock failure would.
type refusalUnlockFault struct {
	taskdir.BaseFaultInjector
	failure error
	fired   bool
}

func (*refusalUnlockFault) OnLockFileBarrier(string) error      { return nil }
func (*refusalUnlockFault) OnLockParentDirBarrier(string) error { return nil }

func (f *refusalUnlockFault) OnFlock(path string, operation int) error {
	if operation == unix.LOCK_UN && filepath.Base(path) == ".operation.lock" && !f.fired {
		f.fired = true
		return f.failure
	}
	return nil
}

// TestAbsentRefusalKeepsJoinedUnlockFault proves an absent refusal is
// reported as absent only when absence is the whole error: a lock-release
// failure joined to it is a fault, never "no refusal".
func TestAbsentRefusalKeepsJoinedUnlockFault(t *testing.T) {
	store, request, binding := inspectionFixture(t)
	request.PriorSession = &task.PriorSession{Provider: request.Provider, ConversationID: "session-1", PredecessorTaskID: refusalPredecessorID}
	op, err := OpenOperation(store, request, binding, time.Unix(100, 0))
	mustInspection(t, err)
	t.Cleanup(func() { mustInspection(t, op.Close()) })
	permit, err := op.ClaimStart(time.Unix(101, 0))
	mustInspection(t, err)
	mustInspection(t, permit.Consume())
	mustInspection(t, op.Complete(ResultUnavailable, nil, time.Unix(102, 0)))

	fault := &refusalUnlockFault{failure: errors.New("injected refusal read unlock failure")}
	store.SetFaultInjector(fault)
	refusal, err := op.ReadPredecessorRefusalContext(t.Context())
	store.SetFaultInjector(nil)
	if !fault.fired || refusal != nil || !errors.Is(err, fault.failure) {
		t.Fatalf("absent refusal with unlock fault = %+v, %v; want the unlock fault", refusal, err)
	}
}

// TestRefusedInspectionRemainsSettleable proves a completed inspection that
// carries the worker's predecessor refusal is ordinary journal evidence for
// operator settlement: a lifetime left open after completion is still
// settleable, exactly as an unrefused unavailable inspection is.
func TestRefusedInspectionRemainsSettleable(t *testing.T) {
	_, op, pin, queue := nativeMaintenanceFixtureFor(t, func(request *task.TaskRecord) {
		request.PriorSession = &task.PriorSession{Provider: request.Provider, ConversationID: "session-1", PredecessorTaskID: refusalPredecessorID}
	})
	permit, err := op.ClaimStart(time.Now())
	mustInspection(t, err)
	mustInspection(t, permit.Consume())
	mustInspection(t, op.CompletePredecessorRefusalContext(t.Context(), time.Now()))
	native := maintenanceNative{boot: "inspection-boot"}
	_, challenge, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native)
	mustInspection(t, err)
	winner, err := op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, native)
	mustInspection(t, err)
	if winner == nil {
		t.Fatal("refused inspection settlement recorded no disposition")
	}
	refusal, err := op.ReadPredecessorRefusalContext(t.Context())
	mustInspection(t, err)
	if refusal == nil {
		t.Fatal("settlement hid the worker refusal")
	}
}
