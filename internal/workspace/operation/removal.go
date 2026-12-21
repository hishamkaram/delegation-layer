package operation

import (
	"context"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
	"github.com/hishamkaram/delegation-layer/internal/workspace/operation/internal/attemptlog"
	cpremoval "github.com/hishamkaram/delegation-layer/internal/workspace/operation/internal/checkpoint"
)

// ErrCheckpointRemovalHeadChanged reports that another attempt was registered
// after the caller observed the attempt head. The caller's removal request
// stays unreferenced and must never be submitted.
var ErrCheckpointRemovalHeadChanged prooferr.DurabilityVerdict = checkpointHeadChangedError{}

type checkpointHeadChangedError struct{}

func (checkpointHeadChangedError) Error() string {
	return os.ErrExist.Error() + ": checkpoint removal attempt head changed"
}
func (checkpointHeadChangedError) Unwrap() error      { return os.ErrExist }
func (checkpointHeadChangedError) DurabilityVerdict() {}

// RegisterCheckpointRemoval appends removal as the next attempt only when the
// registered head still equals expectedHead (0 before any attempt). An
// attempt already registered for removal is returned with created=false, so a
// registration whose result was lost replays to the same record. The
// transaction only reads and writes this journal's records.
func (o *Operation) RegisterCheckpointRemoval(ctx context.Context, removal *Operation, expectedHead uint64) (checkpointcontract.CheckpointRemovalReference, bool, error) {
	if err := wrecord.RequireActing(o.reading); err != nil {
		return checkpointcontract.CheckpointRemovalReference{}, false, err
	}
	if err := o.requireCheckpointRemoval(removal); err != nil {
		return checkpointcontract.CheckpointRemovalReference{}, false, err
	}
	// A changed head is a verdict on the attempts read; it is returned only
	// once the transaction proved them.
	registered, err := wrecord.LockedValue(ctx, o.control, func(tx *taskdir.ControlTransaction) (attemptlog.Registration, error) {
		if err := o.requireCheckpointCreation(); err != nil {
			return attemptlog.Registration{}, err
		}
		return attemptlog.Register(tx, o.request.OperationID, removal.request, removal.digest, expectedHead)
	})
	if err == nil && registered.HeadChanged {
		err = ErrCheckpointRemovalHeadChanged
	}
	if err != nil {
		return checkpointcontract.CheckpointRemovalReference{}, false, err
	}
	return registered.Attempt, registered.Created, nil
}

// CheckpointRemovalAttempts reads the complete registered attempts 1..N.
func (o *Operation) CheckpointRemovalAttempts(ctx context.Context) ([]checkpointcontract.CheckpointRemovalReference, error) {
	return wrecord.ReadValue(ctx, o.control, o.reading, o.readCheckpointRemovalAttemptsTx)
}

// RecordCheckpointRemovalReceipt persists the coordinator's qualified
// disposition of one registered attempt after its closure. The receipt must
// close exactly the registered reference of removal. Removed requires this
// checkpoint's candidate; without one the qualified success is
// nothing_to_remove. A failed attempt occupies only its own sequence.
func (o *Operation) RecordCheckpointRemovalReceipt(ctx context.Context, removal *Operation, receipt checkpointcontract.CheckpointRemovalReceipt) error {
	if err := wrecord.RequireActing(o.reading); err != nil {
		return err
	}
	if err := o.requireCheckpointRemoval(removal); err != nil {
		return err
	}
	if err := removal.requireRegisteredAttempt(receipt.Attempt); err != nil {
		return err
	}
	if err := checkpointcontract.ValidateCheckpointRemovalReceipt(receipt, receipt.Attempt); err != nil {
		return err
	}
	return o.control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := o.requireRegisteredAttemptTx(tx, receipt.Attempt); err != nil {
			return err
		}
		if receipt.Status == checkpointcontract.CheckpointRemoved {
			if _, err := o.readCheckpointCandidateTx(tx); task.RecordAbsent(err) {
				return prooferr.Classify(taskfault.ErrIdentityMismatch, err)
			} else if err != nil {
				return err
			}
		}
		name := cpremoval.ReceiptName(receipt.Attempt.Sequence)
		if _, err := tx.Put(name, receipt); err != nil {
			return err
		}
		return tx.Verify(name, receipt)
	})
}

// CheckpointRemovalReceipt reads the qualified disposition of one registered
// attempt. A missing receipt is absent: the attempt is not yet closed.
func (o *Operation) CheckpointRemovalReceipt(ctx context.Context, attempt checkpointcontract.CheckpointRemovalReference) (checkpointcontract.CheckpointRemovalReceipt, error) {
	return wrecord.ReadValue(ctx, o.control, o.reading, func(tx *taskdir.ControlTransaction) (checkpointcontract.CheckpointRemovalReceipt, error) {
		var receipt checkpointcontract.CheckpointRemovalReceipt
		if err := o.requireRegisteredAttemptTx(tx, attempt); err != nil {
			return receipt, err
		}
		name := cpremoval.ReceiptName(attempt.Sequence)
		if err := tx.Read(name, &receipt); err != nil {
			return receipt, wrecord.ClassifyRead(err)
		}
		if err := checkpointcontract.ValidateCheckpointRemovalReceipt(receipt, attempt); err != nil {
			return receipt, wrecord.Refuse(tx, err)
		}
		if err := tx.Verify(name, receipt); err != nil {
			return receipt, err
		}
		if receipt.Status != checkpointcontract.CheckpointRemoved {
			return receipt, nil
		}
		_, err := o.readCheckpointCandidateTx(tx)
		return receipt, wrecord.Require(tx, err)
	})
}

// requireCheckpointRemoval binds a removal request to this creation: same
// root, subject naming this checkpoint and its exact creation digest.
func (o *Operation) requireCheckpointRemoval(removal *Operation) error {
	if err := o.requireCheckpointCreation(); err != nil {
		return err
	}
	if removal == nil {
		return taskfault.ErrIdentityMismatch
	}
	return cpremoval.BindRemoval(removal.request, o.request.RootID, o.request.OperationID, o.digest)
}

// requireRegisteredAttempt checks that a reference registers this removal
// operation and its exact request digest.
func (o *Operation) requireRegisteredAttempt(attempt checkpointcontract.CheckpointRemovalReference) error {
	return checkpointcontract.ValidateCheckpointRemovalReference(attempt, o.request, o.digest)
}

func (o *Operation) requireRegisteredAttemptTx(tx *taskdir.ControlTransaction, attempt checkpointcontract.CheckpointRemovalReference) error {
	attempts, err := o.readCheckpointRemovalAttemptsTx(tx)
	if err != nil {
		return err
	}
	if !cpremoval.Registered(attempts, attempt) {
		return tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	return nil
}

func (o *Operation) readCheckpointRemovalAttemptsTx(tx *taskdir.ControlTransaction) ([]checkpointcontract.CheckpointRemovalReference, error) {
	if err := o.requireCheckpointCreation(); err != nil {
		return nil, err
	}
	return attemptlog.Read(tx, o.request.OperationID)
}
