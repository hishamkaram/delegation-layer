package resource

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	forgetcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/forget"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/forget"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/operationproof"
)

// RecordForgetIntent creates the exact deletion inventory once. No ref or
// artifact is removed by this method.
func (r *Resource) RecordForgetIntent(ctx context.Context, intent forgetcontract.ForgetIntent) error {
	if err := wrecord.RequireActing(r.reading); err != nil {
		return err
	}
	if err := forget.ValidateIntent(intent, r.request.WorkspaceID); err != nil {
		return err
	}
	return r.control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if _, err := tx.Put(forget.IntentName, intent); err != nil {
			return err
		}
		return tx.Verify(forget.IntentName, intent)
	})
}

func (r *Resource) ForgetIntent(ctx context.Context) (forgetcontract.ForgetIntent, error) {
	return wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) (forgetcontract.ForgetIntent, error) {
		return readForgetIntentTx(tx, r.request.WorkspaceID)
	})
}

// RecordForgotten publishes the terminal tombstone after the coordinator has
// completed every listed deletion. Storage itself never deletes inventory.
func (r *Resource) RecordForgotten(ctx context.Context, operationID string) error {
	if err := wrecord.RequireActing(r.reading); err != nil {
		return err
	}
	if err := recordid.ValidateTaskID(operationID); err != nil {
		return err
	}
	record := forgetcontract.ForgottenRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: r.request.WorkspaceID, OperationID: operationID}
	return r.control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := validateForgottenAgainstIntentTx(tx, record); err != nil {
			return err
		}
		if _, err := tx.Put(forget.ReceiptName, record); err != nil {
			return err
		}
		return tx.Verify(forget.ReceiptName, record)
	})
}

func (r *Resource) Forgotten(ctx context.Context) (forgetcontract.ForgottenRecord, error) {
	return wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) (forgetcontract.ForgottenRecord, error) {
		return readForgottenTx(tx, r.request.WorkspaceID)
	})
}

func readForgetIntentTx(tx *taskdir.ControlTransaction, workspaceID string) (forgetcontract.ForgetIntent, error) {
	var intent forgetcontract.ForgetIntent
	if err := tx.Read(forget.IntentName, &intent); err != nil {
		return forgetcontract.ForgetIntent{}, wrecord.ClassifyRead(err)
	}
	if err := forget.ValidateIntent(intent, workspaceID); err != nil {
		return forgetcontract.ForgetIntent{}, wrecord.Refuse(tx, err)
	}
	if err := tx.Verify(forget.IntentName, intent); err != nil {
		return forgetcontract.ForgetIntent{}, err
	}
	return intent, nil
}

func readForgottenTx(tx *taskdir.ControlTransaction, workspaceID string) (forgetcontract.ForgottenRecord, error) {
	var record forgetcontract.ForgottenRecord
	if err := tx.Read(forget.ReceiptName, &record); err != nil {
		return forgetcontract.ForgottenRecord{}, wrecord.ClassifyRead(err)
	}
	if !operationproof.Bound(record.SchemaVersion, record.WorkspaceID, workspaceID) {
		return forgetcontract.ForgottenRecord{}, tx.Refuse(errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch))
	}
	if err := operationproof.ValidateIDs(record.WorkspaceID, record.OperationID); err != nil {
		return forgetcontract.ForgottenRecord{}, wrecord.Refuse(tx, err)
	}
	if err := validateForgottenAgainstIntentTx(tx, record); err != nil {
		return forgetcontract.ForgottenRecord{}, err
	}
	if err := tx.Verify(forget.ReceiptName, record); err != nil {
		return forgetcontract.ForgottenRecord{}, err
	}
	return record, nil
}

func validateForgottenAgainstIntentTx(tx *taskdir.ControlTransaction, record forgetcontract.ForgottenRecord) error {
	intent, err := readForgetIntentTx(tx, record.WorkspaceID)
	if err != nil {
		return wrecord.Require(tx, err)
	}
	if err = operationproof.Match(intent.OperationID, record.OperationID); err != nil {
		return tx.Refuse(err)
	}
	return nil
}
