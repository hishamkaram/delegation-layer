package resource

import (
	"context"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	wrecord "github.com/hishamkaram/delegation-layer/internal/workspace/internal/record"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/attachment"
)

// RecordOperation binds the workspace to an immutable auxiliary request.
// The pointer stores only the operation identity and kind; the full request
// remains authoritative in its operation journal.
func (r *Resource) RecordOperation(ctx context.Context, operation contract.OperationRequest) error {
	if err := wrecord.RequireActing(r.reading); err != nil {
		return err
	}
	if _, err := contract.ValidateOperation(operation, r.request.RootID); err != nil {
		return err
	}
	if !attachment.Allows(operation, r.request.WorkspaceID) {
		return taskfault.ErrIdentityMismatch
	}
	reference := attachment.Reference(operation)
	return r.control.WithLock(ctx, func(tx *taskdir.ControlTransaction) error {
		if _, err := tx.Put(attachment.Name(operation.OperationID), reference); err != nil {
			return err
		}
		return tx.Verify(attachment.Name(operation.OperationID), reference)
	})
}

// OperationIDs enumerates only operation records whose decoded identities and
// canonical bytes validate; filenames are indexes, never authority.
func (r *Resource) OperationIDs(ctx context.Context) ([]string, error) {
	ids, err := wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) ([]string, error) {
		names, err := tx.RecordNames()
		if err != nil {
			return nil, err
		}
		var ids []string
		for _, name := range names {
			id, candidate, parseErr := attachment.Parse(name)
			if parseErr != nil {
				return nil, tx.Refuse(parseErr)
			}
			if !candidate {
				continue
			}
			reference, readErr := readOperationReferenceTx(tx, r.request.WorkspaceID, id)
			if readErr != nil {
				return nil, wrecord.Require(tx, readErr)
			}
			if reference.OperationID != id {
				return nil, tx.Refuse(taskfault.ErrIdentityMismatch)
			}
			ids = append(ids, id)
		}
		return ids, nil
	})
	if err != nil {
		return nil, err
	}
	slices.Sort(ids)
	return ids, nil
}

func readOperationReferenceTx(tx *taskdir.ControlTransaction, workspaceID, operationID string) (contract.OperationReference, error) {
	if recordid.ValidateTaskID(operationID) != nil {
		return contract.OperationReference{}, tx.Refuse(taskfault.ErrIdentityMismatch)
	}
	var reference contract.OperationReference
	if err := tx.Read(attachment.Name(operationID), &reference); err != nil {
		return contract.OperationReference{}, wrecord.ClassifyRead(err)
	}
	if err := attachment.ValidateReference(reference, workspaceID, operationID); err != nil {
		return contract.OperationReference{}, wrecord.Refuse(tx, err)
	}
	if err := tx.Verify(attachment.Name(operationID), reference); err != nil {
		return contract.OperationReference{}, err
	}
	return reference, nil
}

// AssociateOperation elects one immutable operation for an already-authorized
// purpose. A losing candidate has never been submitted. Reopening a purpose
// returns its original deadline, including when that deadline has expired.
func (r *Resource) AssociateOperation(ctx context.Context, purpose string, proposed contract.OperationRequest) (string, error) {
	if err := wrecord.RequireActing(r.reading); err != nil {
		return "", err
	}
	if proposed.WorkspaceID != r.request.WorkspaceID {
		return "", taskfault.ErrIdentityMismatch
	}
	proposedReference := attachment.Reference(proposed)
	if err := attachment.ValidateReference(proposedReference, r.request.WorkspaceID, proposed.OperationID); err != nil {
		return "", err
	}
	return wrecord.LockedValue(ctx, r.control, func(tx *taskdir.ControlTransaction) (string, error) {
		var winnerID string
		var winner contract.OperationReference
		readErr := tx.Read(purpose, &winner)
		if task.RecordAbsent(readErr) {
			winner = proposedReference
			if _, err := tx.Put(purpose, winner); err != nil {
				return winnerID, err
			}
		} else if readErr != nil {
			return winnerID, wrecord.ClassifyRead(readErr)
		}
		if err := attachment.ValidateReference(winner, r.request.WorkspaceID, winner.OperationID); err != nil {
			return winnerID, wrecord.Refuse(tx, err)
		}
		if winner.Kind != proposed.Kind {
			return winnerID, tx.Refuse(taskfault.ErrIdentityMismatch)
		}
		if err := tx.Verify(purpose, winner); err != nil {
			return winnerID, err
		}
		winnerID = winner.OperationID
		return winnerID, nil
	})
}

func (r *Resource) AssociatedOperation(ctx context.Context, purpose string) (contract.OperationReference, error) {
	return wrecord.ReadValue(ctx, r.control, r.reading, func(tx *taskdir.ControlTransaction) (contract.OperationReference, error) {
		var reference contract.OperationReference
		if err := tx.Read(purpose, &reference); err != nil {
			return reference, wrecord.ClassifyRead(err)
		}
		if err := attachment.ValidateReference(reference, r.request.WorkspaceID, reference.OperationID); err != nil {
			return reference, wrecord.Refuse(tx, err)
		}
		return reference, tx.Verify(purpose, reference)
	})
}
