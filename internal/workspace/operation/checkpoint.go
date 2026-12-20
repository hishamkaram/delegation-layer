package operation

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
)

// A checkpoint creation journal owns its immutable candidate and qualified
// receipt beside the request. The worker writes the candidate inside its live
// lifetime; the coordinator writes the receipt after canonical closure.
const (
	checkpointCandidateName = "checkpoint-candidate.json"
	checkpointReceiptName   = "checkpoint-receipt.json"
)

// RecordCheckpointCandidate publishes the exact candidate before its owned ref
// is created. Only a live lifetime may create it; after closure an identical
// winner replays and any other candidate is refused.
func (o *Operation) RecordCheckpointCandidate(ctx context.Context, candidate checkpointcontract.CheckpointCandidate) error {
	if err := wrecord.RequireActing(o.reading); err != nil {
		return err
	}
	if err := checkpointcontract.ValidateCheckpointCandidate(candidate, o.request, o.digest); err != nil {
		return err
	}
	return o.WithLifetimeLaunchPermissionOrReplayContext(ctx, func(tx *taskdir.ControlTransaction) error {
		if _, err := o.readCheckpointCandidateTx(tx); err != nil {
			return err
		}
		return tx.Verify(checkpointCandidateName, candidate)
	}, func(tx *taskdir.ControlTransaction) error {
		if _, err := tx.Put(checkpointCandidateName, candidate); err != nil {
			return err
		}
		return tx.Verify(checkpointCandidateName, candidate)
	})
}

// CheckpointCandidate reads the exact candidate bound to this request. An
// absent candidate is reported as absent, never fabricated.
func (o *Operation) CheckpointCandidate(ctx context.Context) (checkpointcontract.CheckpointCandidate, error) {
	return wrecord.ReadValue(ctx, o.control, o.reading, func(tx *taskdir.ControlTransaction) (checkpointcontract.CheckpointCandidate, error) {
		return o.readCheckpointCandidateTx(tx)
	})
}

// RecordCheckpointReceipt persists the coordinator's qualified creation
// disposition after canonical closure. It needs no launch permission and
// never decides the closure kind: only the coordinator's native proof may
// qualify a checkpointed receipt. A candidate echo must equal the stored
// candidate exactly.
func (o *Operation) RecordCheckpointReceipt(ctx context.Context, receipt checkpointcontract.CheckpointReceipt) error {
	if err := wrecord.RequireActing(o.reading); err != nil {
		return err
	}
	if err := checkpointcontract.ValidateCheckpointReceipt(receipt, o.request, o.digest); err != nil {
		return err
	}
	return o.control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := o.requireReceiptCandidateTx(tx, receipt, taskfault.ErrIdentityMismatch); err != nil {
			return err
		}
		if _, err := tx.Put(checkpointReceiptName, receipt); err != nil {
			return err
		}
		return tx.Verify(checkpointReceiptName, receipt)
	})
}

// CheckpointReceipt reads the qualified creation disposition.
func (o *Operation) CheckpointReceipt(ctx context.Context) (checkpointcontract.CheckpointReceipt, error) {
	return wrecord.ReadValue(ctx, o.control, o.reading, func(tx *taskdir.ControlTransaction) (checkpointcontract.CheckpointReceipt, error) {
		var receipt checkpointcontract.CheckpointReceipt
		if err := o.requireCheckpointCreation(); err != nil {
			return receipt, err
		}
		if err := tx.Read(checkpointReceiptName, &receipt); err != nil {
			return receipt, wrecord.ClassifyRead(err)
		}
		if err := checkpointcontract.ValidateCheckpointReceipt(receipt, o.request, o.digest); err != nil {
			return receipt, wrecord.Refuse(tx, err)
		}
		if err := tx.Verify(checkpointReceiptName, receipt); err != nil {
			return receipt, err
		}
		return receipt, o.requireReceiptCandidateTx(tx, receipt, errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch))
	})
}

func (o *Operation) requireCheckpointCreation() error {
	if o.request.Kind != contract.OperationCheckpoint {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func (o *Operation) readCheckpointCandidateTx(tx *taskdir.ControlTransaction) (checkpointcontract.CheckpointCandidate, error) {
	if err := o.requireCheckpointCreation(); err != nil {
		return checkpointcontract.CheckpointCandidate{}, err
	}
	var candidate checkpointcontract.CheckpointCandidate
	if err := tx.Read(checkpointCandidateName, &candidate); err != nil {
		return checkpointcontract.CheckpointCandidate{}, wrecord.ClassifyRead(err)
	}
	if err := checkpointcontract.ValidateCheckpointCandidate(candidate, o.request, o.digest); err != nil {
		return checkpointcontract.CheckpointCandidate{}, wrecord.Refuse(tx, err)
	}
	if err := tx.Verify(checkpointCandidateName, candidate); err != nil {
		return checkpointcontract.CheckpointCandidate{}, err
	}
	return candidate, nil
}

// requireReceiptCandidateTx binds a receipt's candidate echo to the stored
// candidate. A missing stored candidate is an evidence fault; a different one
// is reported with the caller's mismatch classification.
func (o *Operation) requireReceiptCandidateTx(tx *taskdir.ControlTransaction, receipt checkpointcontract.CheckpointReceipt, mismatch error) error {
	if receipt.Candidate == nil {
		return nil
	}
	stored, err := o.readCheckpointCandidateTx(tx)
	if err != nil {
		return wrecord.Require(tx, err)
	}
	if stored != *receipt.Candidate {
		return mismatch
	}
	return nil
}
