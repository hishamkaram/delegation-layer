package operation

import (
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
)

func TestOperationRequestCloneDetachesNestedCheckpointState(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	deadline := time.Now().Add(time.Hour)
	input := journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), deadline)
	operation := openCheckpointOperation(t, store, input)
	want := journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), deadline)
	wantDigest := canonicalDigest(t, want)

	input.Checkpoint.Cwd = "/elsewhere"
	input.Checkpoint.CwdIdentity.Inode = 99
	returned := operation.Request()
	returned.Checkpoint.Kind = contract.CheckpointManaged
	returned.Checkpoint.CwdIdentity.Device = 98
	if got := operation.Request(); !reflect.DeepEqual(got, want) || operation.Digest() != wantDigest {
		t.Fatalf("retained request=%+v digest=%s, want %+v digest=%s", got, operation.Digest(), want, wantDigest)
	}
	loaded, err := LoadOperation(t.Context(), store, want.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	defer closeOperation(t, loaded)
	if !reflect.DeepEqual(loaded.Request(), want) || loaded.Digest() != wantDigest {
		t.Fatalf("stored request=%+v digest=%s, want %+v", loaded.Request(), loaded.Digest(), want)
	}

	verify := journaltest.CheckpointBaseRequest(store, journaltest.ID('2'), contract.OperationVerify, deadline)
	verify.WorkspaceID, verify.Arguments = journaltest.ID('3'), []string{"/bin/true", "--flag"}
	verifyOperation := openCheckpointOperation(t, store, verify)
	verify.Arguments[0] = "/bin/false"
	verifyOperation.Request().Arguments[1] = "--other"
	if got := verifyOperation.Request().Arguments; !slices.Equal(got, []string{"/bin/true", "--flag"}) {
		t.Fatalf("retained arguments=%v", got)
	}
}

func TestCheckpointCandidateCreateOnceReplayAndConflict(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	operation := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), time.Now().Add(time.Hour)))
	if _, err := operation.CheckpointCandidate(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("missing candidate error=%v, want absent", err)
	}
	candidate := journaltest.CheckpointCandidate(t, operation)
	if err := operation.RecordCheckpointCandidate(t.Context(), candidate); err != nil {
		t.Fatal(err)
	}
	assertCheckpointRecordBytes(t, store, operation, checkpointCandidateName, candidate)
	if err := operation.RecordCheckpointCandidate(t.Context(), candidate); err != nil {
		t.Fatalf("identical candidate replay failed: %v", err)
	}
	conflicting := candidate
	conflicting.IndexSHA256 = journaltest.SHA('9')
	if err := operation.RecordCheckpointCandidate(t.Context(), conflicting); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("conflicting candidate error=%v, want evidence fault", err)
	}
	if stored, err := operation.CheckpointCandidate(t.Context()); err != nil || stored != candidate {
		t.Fatalf("stored candidate=%+v err=%v", stored, err)
	}
}

func TestCheckpointCandidateAmbiguousWriteReplaysOneWinner(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	operation := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), time.Now().Add(time.Hour)))
	candidate := journaltest.CheckpointCandidate(t, operation)
	fault := &postLinkBarrierFault{name: checkpointCandidateName}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	if err := operation.RecordCheckpointCandidate(t.Context(), candidate); !errors.Is(err, prooferr.ErrUncertainDurability) || !fault.fired {
		t.Fatalf("ambiguous candidate error=%v fired=%t", err, fault.fired)
	}
	if stored, err := operation.CheckpointCandidate(t.Context()); err != nil || stored != candidate {
		t.Fatalf("linked winner was not read back: %+v %v", stored, err)
	}
	if err := operation.RecordCheckpointCandidate(t.Context(), candidate); err != nil {
		t.Fatalf("matching replay after ambiguity failed: %v", err)
	}
	conflicting := candidate
	conflicting.TreeOID = strings.Repeat("f", 40)
	conflicting.CommitPayload = strings.Replace(conflicting.CommitPayload, candidate.TreeOID, conflicting.TreeOID, 1)
	if err := operation.RecordCheckpointCandidate(t.Context(), conflicting); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("conflicting candidate after ambiguity error=%v", err)
	}
}

func TestCheckpointCandidateBindsFullRequestDigest(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	operation := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), time.Now().Add(time.Hour)))
	foreign := journaltest.CheckpointCandidate(t, operation)
	foreign.RequestSHA256 = journaltest.SHA('7')
	foreign.CommitPayload = journaltest.CheckpointPayload(foreign.TreeOID, foreign.ObservedHEAD, foreign.OperationID, foreign.RequestSHA256)
	if err := operation.RecordCheckpointCandidate(t.Context(), foreign); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("foreign-digest candidate error=%v", err)
	}
	if _, err := operation.CheckpointCandidate(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("refused candidate was written: %v", err)
	}
	if _, err := operation.control.PutContext(t.Context(), checkpointCandidateName, foreign); err != nil {
		t.Fatal(err)
	}
	if _, err := operation.CheckpointCandidate(t.Context()); !errors.Is(err, task.ErrEvidenceFault) || task.RecordAbsent(err) {
		t.Fatalf("stored foreign-digest candidate error=%v, want evidence fault", err)
	}

	verify := journaltest.CheckpointBaseRequest(store, journaltest.ID('2'), contract.OperationVerify, time.Now().Add(time.Hour))
	verify.WorkspaceID, verify.Arguments = journaltest.ID('3'), []string{"/bin/true"}
	other := openCheckpointOperation(t, store, verify)
	if _, err := other.CheckpointCandidate(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("non-checkpoint candidate read error=%v", err)
	}
}

// TestCheckpointRecordsAfterClosureNeedNoLaunchPermission proves the
// candidate is fenced by the live launch permission while the qualified
// receipt is persisted after closure without any launch claim. Closure here
// is the unlaunched fence; qualifying the receipt's closure stays with the
// coordinator.
func TestCheckpointRecordsAfterClosureNeedNoLaunchPermission(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	operation := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), time.Now().Add(-time.Second)))
	candidate := journaltest.CheckpointCandidate(t, operation)
	if err := operation.RecordCheckpointCandidate(t.Context(), candidate); err != nil {
		t.Fatal(err)
	}
	if _, err := operation.SealLifetimeUnlaunchedContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := operation.Claim(t.Context(), "start.json"); !errors.Is(err, lifetimerecord.ErrLifetimeUnlaunched) {
		t.Fatalf("closed lifetime granted a launch claim: %v", err)
	}
	changed := candidate
	changed.IndexSHA256 = journaltest.SHA('8')
	if err := operation.RecordCheckpointCandidate(t.Context(), changed); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("closed lifetime accepted a different candidate: %v", err)
	}
	if err := operation.RecordCheckpointCandidate(t.Context(), candidate); err != nil {
		t.Fatalf("closed lifetime refused exact candidate replay: %v", err)
	}
	receipt := journaltest.CheckpointedReceipt(operation, candidate)
	if err := operation.RecordCheckpointReceipt(t.Context(), receipt); err != nil {
		t.Fatalf("post-closure receipt failed: %v", err)
	}
	assertCheckpointRecordBytes(t, store, operation, checkpointReceiptName, receipt)
	if stored, err := operation.CheckpointReceipt(t.Context()); err != nil || !reflect.DeepEqual(stored, receipt) {
		t.Fatalf("stored receipt=%+v err=%v", stored, err)
	}
	if err := operation.RecordCheckpointReceipt(t.Context(), receipt); err != nil {
		t.Fatalf("matching receipt replay failed: %v", err)
	}
	unavailable := unavailableCheckpointReceipt(operation, checkpointcontract.CheckpointFailed)
	if err := operation.RecordCheckpointReceipt(t.Context(), unavailable); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("conflicting receipt error=%v", err)
	}
}

func TestCheckpointCandidateRefusedWithoutLiveLaunchPermission(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	operation := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), time.Now().Add(-time.Second)))
	if _, err := operation.SealLifetimeUnlaunchedContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := operation.RecordCheckpointCandidate(t.Context(), journaltest.CheckpointCandidate(t, operation)); !errors.Is(err, lifetimerecord.ErrLifetimeUnlaunched) {
		t.Fatalf("closed lifetime created a candidate: %v", err)
	}
	if _, err := operation.CheckpointCandidate(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("candidate read fabricated a record: %v", err)
	}
}

func TestCheckpointReceiptBindsStoredCandidate(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	operation := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), time.Now().Add(time.Hour)))
	candidate := journaltest.CheckpointCandidate(t, operation)
	receipt := journaltest.CheckpointedReceipt(operation, candidate)
	if err := operation.RecordCheckpointReceipt(t.Context(), receipt); !errors.Is(err, task.ErrEvidenceFault) || task.RecordAbsent(err) {
		t.Fatalf("receipt without stored candidate error=%v", err)
	}
	if err := operation.RecordCheckpointCandidate(t.Context(), candidate); err != nil {
		t.Fatal(err)
	}
	different := candidate
	different.IndexSHA256 = journaltest.SHA('6')
	if err := operation.RecordCheckpointReceipt(t.Context(), journaltest.CheckpointedReceipt(operation, different)); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("receipt with a different candidate error=%v", err)
	}
	if _, err := operation.control.PutContext(t.Context(), checkpointReceiptName, journaltest.CheckpointedReceipt(operation, different)); err != nil {
		t.Fatal(err)
	}
	if _, err := operation.CheckpointReceipt(t.Context()); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("stored receipt with a different candidate error=%v", err)
	}
}

func TestCheckpointUnavailableReceiptKeepsDurableCandidate(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	operation := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), time.Now().Add(time.Hour)))
	candidate := journaltest.CheckpointCandidate(t, operation)
	if err := operation.RecordCheckpointCandidate(t.Context(), candidate); err != nil {
		t.Fatal(err)
	}
	receipt := unavailableCheckpointReceipt(operation, checkpointcontract.CheckpointResultUnavailable)
	if err := operation.RecordCheckpointReceipt(t.Context(), receipt); err != nil {
		t.Fatal(err)
	}
	if stored, err := operation.CheckpointCandidate(t.Context()); err != nil || stored != candidate {
		t.Fatalf("unavailable receipt hid the durable candidate: %+v %v", stored, err)
	}
	if _, err := operation.Result(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("receipt fabricated an operation result: %v", err)
	}
}

type postLinkBarrierFault struct {
	faultfixture.BaseFaultInjector
	name  string
	fired bool
}

func (f *postLinkBarrierFault) OnPostLinkDirBarrier(destPath string) error {
	if f.fired || filepath.Base(destPath) != f.name {
		return nil
	}
	f.fired = true
	return errors.New("injected post-link barrier failure")
}

func openCheckpointOperation(t *testing.T, store *taskdir.Store, request contract.OperationRequest) *Operation {
	t.Helper()
	operation, err := OpenOperation(t.Context(), store, request)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeOperation(t, operation) })
	return operation
}

func closeOperation(t *testing.T, operation *Operation) {
	t.Helper()
	if err := operation.Close(); err != nil {
		t.Error(err)
	}
}

func unavailableCheckpointReceipt(operation *Operation, reason string) checkpointcontract.CheckpointReceipt {
	return checkpointcontract.CheckpointReceipt{
		SchemaVersion: task.SchemaVersion, OperationID: operation.Request().OperationID, RequestSHA256: operation.Digest(),
		Status: checkpointcontract.CheckpointUnavailable, ReasonCode: reason, TerminationSHA256: journaltest.SHA('1'), WorkerWaitSHA256: journaltest.SHA('2'),
	}
}

func canonicalDigest(t *testing.T, record contract.OperationRequest) string {
	t.Helper()
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	return taskdigest.ComputeSHA256(data)
}

func assertCheckpointRecordBytes[Record any](t *testing.T, store *taskdir.Store, operation *Operation, name string, record Record) {
	t.Helper()
	journaltest.AssertRecordBytes(t, filepath.Join(store.Root, "workspace-operations", operation.Request().OperationID, name), record)
}
