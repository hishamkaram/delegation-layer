package operation

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/nativefixture"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/prooffault"

	"golang.org/x/sys/unix"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

var refusalPredecessorID = strings.Repeat("b", 32)

// continuationRefusalOperation opens a started journal for a prospective
// noninteractive exact-session continuation of refusalPredecessorID.
func continuationRefusalOperation(t *testing.T, configure func(*taskspec.TaskRecord)) *Operation {
	t.Helper()
	store, request, binding := opfixture.New(t)
	request.PriorSession = &taskspec.PriorSession{Provider: request.Provider, ConversationID: "session-1", PredecessorTaskID: refusalPredecessorID}
	if configure != nil {
		configure(&request)
	}
	op, err := OpenOperation(store, request, binding, time.Unix(100, 0))
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })
	permit, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, permit.Consume())
	opfixture.Must(t, op.RecordReceipt(42))
	return op
}

func TestPredecessorRefusalIsAuthoritativeOnlyBesideCompletedUnavailableResult(t *testing.T) {
	op := continuationRefusalOperation(t, nil)
	refusal, err := op.ReadPredecessorRefusalContext(t.Context())
	if err != nil || refusal != nil {
		t.Fatalf("refusal before completion = %+v, %v; want none", refusal, err)
	}
	opfixture.Must(t, op.CompletePredecessorRefusalContext(t.Context(), time.Unix(102, 0)))

	refusal, err = op.ReadPredecessorRefusalContext(t.Context())
	opfixture.Must(t, err)
	want := contract.RefusalRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: op.Digest(), Reason: contract.RefusalPredecessorPruned, PredecessorTaskID: refusalPredecessorID}
	if refusal == nil || *refusal != want {
		t.Fatalf("refusal = %+v, want %+v", refusal, want)
	}
	// The result vocabulary and completion classification are unchanged, so
	// every existing reader sees an ordinary unavailable inspection.
	result, completion, err := op.ReadCompleted()
	opfixture.Must(t, err)
	if result.Reason != contract.ResultUnavailable || len(result.Facts) != 0 || completion.NativeExit != "unavailable" {
		t.Fatalf("completed pair = %+v / %+v, want ordinary unavailable", result, completion)
	}
	if err = op.RecordWorkerSuccess(42); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("refused inspection promoted by worker success: %v", err)
	}
	// Replaying the same refusal completion is create-once idempotent.
	opfixture.Must(t, op.CompletePredecessorRefusalContext(t.Context(), time.Unix(102, 0)))
}

func TestOrdinaryUnavailableCompletionRecordsNoRefusal(t *testing.T) {
	op := continuationRefusalOperation(t, nil)
	opfixture.Must(t, op.Complete(contract.ResultUnavailable, nil, time.Unix(102, 0)))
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
	if _, err := op.control.Put(recordname.Refusal, record); err != nil {
		t.Fatal(err)
	}
	refusal, err := op.ReadPredecessorRefusalContext(t.Context())
	if refusal != nil || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("orphan refusal = %+v, %v; want evidence fault", refusal, err)
	}
}

func TestPredecessorRefusalForAnotherPredecessorIsEvidenceFault(t *testing.T) {
	op := continuationRefusalOperation(t, nil)
	opfixture.Must(t, op.Complete(contract.ResultUnavailable, nil, time.Unix(102, 0)))
	record := contract.RefusalRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: op.Digest(), Reason: contract.RefusalPredecessorPruned, PredecessorTaskID: strings.Repeat("c", 32)}
	if _, err := op.control.Put(recordname.Refusal, record); err != nil {
		t.Fatal(err)
	}
	refusal, err := op.ReadPredecessorRefusalContext(t.Context())
	if refusal != nil || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("mismatched refusal = %+v, %v; want evidence fault", refusal, err)
	}
}

func TestPredecessorRefusalRequiresContinuationAndOpenDeadline(t *testing.T) {
	_, plain := opfixture.Open(t, OpenOperation, "")
	permit, err := plain.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, permit.Consume())
	if err = plain.CompletePredecessorRefusalContext(t.Context(), time.Unix(102, 0)); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("fresh request refusal = %v, want evidence fault", err)
	}

	interactive := continuationRefusalOperation(t, func(request *taskspec.TaskRecord) { request.RequestedConfig.Interactive = true })
	opfixture.Must(t, interactive.CompletePredecessorRefusalContext(t.Context(), time.Unix(102, 0)))
	refusal, err := interactive.ReadPredecessorRefusalContext(t.Context())
	if err != nil || refusal == nil || refusal.Reason != contract.RefusalPredecessorPruned {
		t.Fatalf("interactive refusal = %+v, %v; want the pruned predecessor", refusal, err)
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
	faultfixture.BaseFaultInjector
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
	store, request, binding := opfixture.New(t)
	request.PriorSession = &taskspec.PriorSession{Provider: request.Provider, ConversationID: "session-1", PredecessorTaskID: refusalPredecessorID}
	op, err := OpenOperation(store, request, binding, time.Unix(100, 0))
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })
	permit, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, permit.Consume())
	opfixture.Must(t, op.Complete(contract.ResultUnavailable, nil, time.Unix(102, 0)))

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
	_, op, pin, queue := nativeMaintenanceFixtureFor(t, func(request *taskspec.TaskRecord) {
		request.PriorSession = &taskspec.PriorSession{Provider: request.Provider, ConversationID: "session-1", PredecessorTaskID: refusalPredecessorID}
	})
	permit, err := op.ClaimStart(time.Now())
	opfixture.Must(t, err)
	opfixture.Must(t, permit.Consume())
	opfixture.Must(t, op.CompletePredecessorRefusalContext(t.Context(), time.Now()))
	native := nativefixture.Observation{Boot: "inspection-boot"}
	_, challenge, err := op.PrepareMaintenanceDispositionContext(t.Context(), pin, queue, native)
	opfixture.Must(t, err)
	winner, err := op.ConfirmMaintenanceDispositionContext(t.Context(), pin, queue, challenge, native)
	opfixture.Must(t, err)
	if winner == nil {
		t.Fatal("refused inspection settlement recorded no disposition")
	}
	refusal, err := op.ReadPredecessorRefusalContext(t.Context())
	opfixture.Must(t, err)
	if refusal == nil {
		t.Fatal("settlement hid the worker refusal")
	}
}

// A recorded refusal whose completed pair could not be proven durable is
// uncertain, never an evidence fault: a retry repeats the proof and reads the
// same refusal.
func TestPredecessorRefusalKeepsAFailedPairProofUncertain(t *testing.T) {
	op := continuationRefusalOperation(t, nil)
	opfixture.Must(t, op.CompletePredecessorRefusalContext(t.Context(), time.Unix(102, 0)))
	read := func(fault taskdir.FaultInjector) (*contract.RefusalRecord, error) {
		op.store.SetFaultInjector(fault)
		defer op.store.SetFaultInjector(nil)
		return op.ReadPredecessorRefusalContext(t.Context())
	}
	counted := &prooffault.Counted{Fail: -1}
	if refusal, err := read(counted); err != nil || refusal == nil {
		t.Fatalf("recorded refusal = %+v, %v", refusal, err)
	}
	// The completed pair is the last read the reader proves.
	refusal, err := read(&prooffault.Counted{Fail: counted.Seen()})
	if refusal != nil || !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("refusal over a failed pair proof = %+v, %v; want uncertain durability alone", refusal, err)
	}
	if refusal, err = read(nil); err != nil || refusal == nil {
		t.Fatalf("refusal after the proof recovered = %+v, %v", refusal, err)
	}
}
