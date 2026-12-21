package resource

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	releasecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/release"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/operationproof"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/releaseaction"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/removal"
)

func (r *Resource) RecordRelease(ctx context.Context, record releasecontract.ReleaseRecord) error {
	if err := wrecord.RequireActing(r.reading); err != nil {
		return err
	}
	if err := removal.ValidateRelease(record, r.request.WorkspaceID); err != nil {
		return err
	}
	return r.control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if _, err := tx.Put(removal.ReleaseName, record); err != nil {
			return err
		}
		return tx.Verify(removal.ReleaseName, record)
	})
}

func (r *Resource) Release(ctx context.Context) (releasecontract.ReleaseRecord, error) {
	return wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) (releasecontract.ReleaseRecord, error) {
		return readReleaseTx(tx, r.request.WorkspaceID)
	})
}

// RecordRemoved publishes only the terminal removal receipt. It performs no
// filesystem or Git operation and never deletes capture evidence.
func (r *Resource) RecordRemoved(ctx context.Context, operationID string) error {
	if err := wrecord.RequireActing(r.reading); err != nil {
		return err
	}
	if err := recordid.ValidateTaskID(operationID); err != nil {
		return err
	}
	record := releasecontract.RemovedRecord{SchemaVersion: task.SchemaVersion, WorkspaceID: r.request.WorkspaceID, OperationID: operationID}
	return r.control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if err := validateRemovedAgainstReleaseTx(tx, record); err != nil {
			return err
		}
		if _, err := tx.Put(removal.ReceiptName, record); err != nil {
			return err
		}
		return tx.Verify(removal.ReceiptName, record)
	})
}

func (r *Resource) Removed(ctx context.Context) (releasecontract.RemovedRecord, error) {
	return wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) (releasecontract.RemovedRecord, error) {
		return readRemovedTx(tx, r.request.WorkspaceID)
	})
}

func readReleaseTx(tx *taskdir.ControlTransaction, workspaceID string) (releasecontract.ReleaseRecord, error) {
	var record releasecontract.ReleaseRecord
	if err := tx.Read(removal.ReleaseName, &record); err != nil {
		return releasecontract.ReleaseRecord{}, wrecord.ClassifyRead(err)
	}
	if err := removal.ValidateRelease(record, workspaceID); err != nil {
		return releasecontract.ReleaseRecord{}, wrecord.Refuse(tx, err)
	}
	if err := tx.Verify(removal.ReleaseName, record); err != nil {
		return releasecontract.ReleaseRecord{}, err
	}
	return record, nil
}

func readOptionalReleaseTx(tx *taskdir.ControlTransaction, workspaceID string) (releasecontract.ReleaseRecord, bool, error) {
	record, err := readReleaseTx(tx, workspaceID)
	if task.RecordAbsent(err) {
		return releasecontract.ReleaseRecord{}, false, nil
	}
	if err != nil {
		return releasecontract.ReleaseRecord{}, false, err
	}
	return record, true, nil
}

func readRemovedTx(tx *taskdir.ControlTransaction, workspaceID string) (releasecontract.RemovedRecord, error) {
	var record releasecontract.RemovedRecord
	if err := tx.Read(removal.ReceiptName, &record); err != nil {
		return releasecontract.RemovedRecord{}, wrecord.ClassifyRead(err)
	}
	if !operationproof.Bound(record.SchemaVersion, record.WorkspaceID, workspaceID) {
		return releasecontract.RemovedRecord{}, tx.Refuse(errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch))
	}
	if err := operationproof.ValidateIDs(record.WorkspaceID, record.OperationID); err != nil {
		return releasecontract.RemovedRecord{}, wrecord.Refuse(tx, err)
	}
	if err := validateRemovedAgainstReleaseTx(tx, record); err != nil {
		return releasecontract.RemovedRecord{}, err
	}
	if err := tx.Verify(removal.ReceiptName, record); err != nil {
		return releasecontract.RemovedRecord{}, err
	}
	return record, nil
}

func validateRemovedAgainstReleaseTx(tx *taskdir.ControlTransaction, record releasecontract.RemovedRecord) error {
	release, err := readReleaseTx(tx, record.WorkspaceID)
	if err != nil {
		return wrecord.Require(tx, err)
	}
	if err = operationproof.Match(release.OperationID, record.OperationID); err != nil {
		return tx.Refuse(err)
	}
	return nil
}

func (r *Resource) RecordReleaseAction(ctx context.Context, action releasecontract.ReleaseAction) (usecontract.Subject, error) {
	if err := wrecord.RequireActing(r.reading); err != nil {
		return usecontract.Subject{}, err
	}
	data, err := releaseaction.Encode(action, r.request.WorkspaceID)
	if err != nil {
		return usecontract.Subject{}, err
	}
	if _, err = r.control.PutContext(ctx, releaseaction.Name(action.ID), action); err != nil {
		return usecontract.Subject{}, err
	}
	return releaseaction.Subject(action.ID, data), nil
}

func (r *Resource) RecordReleaseCapture(ctx context.Context, reservation usecontract.Reservation, subject usecontract.Subject) error {
	if err := wrecord.RequireActing(r.reading); err != nil {
		return err
	}
	if subject.Kind != usecontract.SubjectOperation {
		return taskfault.ErrIdentityMismatch
	}
	err := r.control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		_, readErr := r.readReleaseActionTx(tx, subject)
		return readErr
	})
	if err != nil {
		return err
	}
	action, err := r.ReleaseAction(ctx, subject)
	if err != nil {
		return err
	}
	return r.recordCaptureObligation(ctx, reservation, subject, nil, action.BudgetNanos)
}

func (r *Resource) ReleaseAction(ctx context.Context, subject usecontract.Subject) (releasecontract.ReleaseAction, error) {
	return wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) (releasecontract.ReleaseAction, error) {
		return r.readReleaseActionTx(tx, subject)
	})
}

func (r *Resource) readReleaseActionTx(tx *taskdir.ControlTransaction, subject usecontract.Subject) (releasecontract.ReleaseAction, error) {
	var action releasecontract.ReleaseAction
	name := releaseaction.Name(subject.ID)
	if err := tx.Read(name, &action); err != nil {
		return action, err
	}
	data, err := controlrecord.MarshalCanonical(action)
	if err != nil {
		return action, err
	}
	if action.SchemaVersion != task.SchemaVersion || !releaseaction.Matches(action, r.request.WorkspaceID, subject, data) {
		return action, tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	return action, tx.Verify(name, action)
}

func (r *Resource) ReadReleaseAction(ctx context.Context, id string) (releasecontract.ReleaseAction, error) {
	if err := recordid.ValidateTaskID(id); err != nil {
		return releasecontract.ReleaseAction{}, err
	}
	return wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) (releasecontract.ReleaseAction, error) {
		var action releasecontract.ReleaseAction
		name := releaseaction.Name(id)
		if err := tx.Read(name, &action); err != nil {
			return action, err
		}
		if err := releaseaction.Validate(action, r.request.WorkspaceID, id); err != nil {
			return action, tx.Refuse(err)
		}
		return action, tx.Verify(name, action)
	})
}

func (r *Resource) ReleaseCaptureAuthorized(ctx context.Context, obligation usecontract.CaptureObligation) error {
	if !releaseaction.AuthorizesCapture(obligation) {
		return task.ErrInvalidPermit
	}
	return r.control.ReadWithLock(ctx, r.reading, func(tx *taskdir.ControlTransaction) error {
		var action releasecontract.ReleaseAction
		name := releaseaction.Name(obligation.Subject.ID)
		if err := tx.Read(name, &action); err != nil {
			return err
		}
		data, err := controlrecord.MarshalCanonical(action)
		if err != nil {
			return err
		}
		if !releaseaction.Matches(action, r.request.WorkspaceID, obligation.Subject, data) {
			return tx.Refuse(errors.Join(taskfault.ErrIdentityMismatch, contract.ErrIdentity))
		}
		return tx.Verify(name, action)
	})
}
