package operation

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	cpremoval "github.com/hishamkaram/delegation-layer/internal/workspace/operation/internal/checkpoint"
)

// seedOperationRecordForTest stores record under name in the operation's
// journal without the checks of its writer, as a damaged journal would hold it.
func seedOperationRecordForTest(t *testing.T, operation *Operation, name string, record any) {
	t.Helper()
	err := operation.control.WithLock(t.Context(), func(tx *taskdir.ControlTransaction) error {
		_, putErr := tx.Put(name, record)
		return putErr
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Every verdict a workspace journal decides from the records its transaction
// read is that verdict only once those records are proven. With the proof
// failing, each reader returns uncertain durability alone, never the verdict
// beside it; once the proof succeeds, the same call is the verdict.
func TestJournalVerdictsFollowTheirProof(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	operation := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), time.Now().Add(time.Hour)))
	defer closeOperation(t, operation)
	seedOperationRecordForTest(t, operation, "receipt.json", contract.Receipt{SchemaVersion: task.SchemaVersion, RequestSHA256: journaltest.SHA('9'), NumericTaskID: 1})
	seedOperationRecordForTest(t, operation, submissionGuardName, operationGuard{SchemaVersion: task.SchemaVersion, RequestSHA256: journaltest.SHA('9')})

	clean := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('4'), time.Now().Add(time.Hour)))
	defer closeOperation(t, clean)

	moved := journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('2'), time.Now().Add(time.Hour))
	closeOperation(t, openCheckpointOperation(t, store, moved))
	moved.OperationID = journaltest.ID('3')
	data, err := controlrecord.MarshalCanonical(moved)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(operationDirectoryForTest(store, journaltest.ID('2')), operationRequestName), data, 0o600); err != nil {
		t.Fatal(err)
	}

	verdicts := map[string]struct {
		verdict error
		call    func() error
	}{
		"receipt": {taskfault.ErrIdentityMismatch, func() error {
			_, readErr := operation.Receipt(t.Context())
			return readErr
		}},
		"submission guard": {task.ErrEvidenceFault, func() error {
			_, readErr := operation.SubmissionClaimed(t.Context())
			return readErr
		}},
		"request": {taskfault.ErrIdentityMismatch, func() error {
			loaded, loadErr := LoadOperation(t.Context(), store, journaltest.ID('2'))
			if loaded != nil {
				closeOperation(t, loaded)
			}
			return loadErr
		}},
		"lifetime observer": {task.ErrEvidenceFault, func() error {
			return ObserveLifetimeContext(t.Context(), store, journaltest.ID('4'), taskdir.ProveControlReads, func(lifetimeread.ControlLifetimeObservation) error {
				return task.ErrEvidenceFault
			})
		}},
		"preparation guard": {task.ErrEvidenceFault, func() error {
			return ObserveLifetimeContext(t.Context(), store, journaltest.ID('1'), taskdir.ProveControlReads, func(lifetimeread.ControlLifetimeObservation) error {
				t.Error("an operation with a mismatched submission guard was observed")
				return nil
			})
		}},
	}
	fault := &journaltest.RefuseProofs{}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	for name, check := range verdicts {
		t.Run(name, func(t *testing.T) {
			fault.Armed = true
			err := check.call()
			fault.Armed = false
			if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, check.verdict) {
				t.Fatalf("verdict over a failed proof = %v; want uncertain durability and no %v", err, check.verdict)
			}
			if err = check.call(); !errors.Is(err, check.verdict) || errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("verdict after the proof recovered = %v; want %v", err, check.verdict)
			}
		})
	}
}

// A mismatched removal attempt is a verdict on a proven record.
func TestCheckpointRemovalAttemptVerdictFollowsItsProof(t *testing.T) {
	checkpoints := journaltest.NewCheckpointStore(t)
	operation := openCheckpointOperation(t, checkpoints, journaltest.OrdinaryCheckpointRequest(checkpoints, journaltest.ID('6'), time.Now().Add(time.Hour)))
	defer closeOperation(t, operation)
	seedOperationRecordForTest(t, operation, cpremoval.AttemptName(1), checkpointcontract.CheckpointRemovalReference{SchemaVersion: task.SchemaVersion, CheckpointID: journaltest.ID('6'), Sequence: 2, OperationID: journaltest.ID('7'), RequestSHA256: journaltest.SHA('7')})

	checkpoints.SetFaultInjector(&journaltest.RefuseProofs{Armed: true})
	_, err := operation.CheckpointRemovalAttempts(t.Context())
	checkpoints.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("removal over a failed proof = %v, want uncertain durability alone", err)
	}
	if _, err = operation.CheckpointRemovalAttempts(t.Context()); !errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("removal after proof recovery = %v, want identity mismatch", err)
	}
}
