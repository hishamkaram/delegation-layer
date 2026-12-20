package checkpoint

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	wsadmission "github.com/hishamkaram/delegation-layer/internal/workspaces/admission"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	removalhead "github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/internal/removal"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/qualification"
	checkpointdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description/checkpoint"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

// ObserveCheckpoint reconciles one checkpoint and describes it. It qualifies
// the creation, redriving an unfinished ordinary helper, and reconciles the
// latest removal attempt without registering another. A managed creation's
// still-active reservation is settled through ReconcileUse under a free use
// owner; a held owner leaves it to that owner. A recovery fault is joined
// with the description of the creation's own records.
func ObserveCheckpoint(ctx context.Context, store *taskdir.Store, deps wssubmission.OperationOptions, checkpointID string) (description checkpointdescription.CheckpointDescription, resultErr error) {
	control, cancel := wssubmission.Control(ctx, deps)
	defer cancel()
	original, err := wsbinding.LoadCheckpointCreation(control, store, checkpointID)
	if err != nil {
		return description, err
	}
	defer func() { resultErr = errors.Join(resultErr, original.Close()) }()
	_, observeErr := qualification.QualifyCheckpoint(control, store, original)
	if observeErr != nil && !wspending.PendingError(observeErr) {
		return description, observeErr
	}
	var recoverErr error
	if original.Request().WorkspaceID == "" {
		if observeErr != nil {
			observeErr = errors.Join(observeErr, wssubmission.ScheduleExistingOperation(control, store, original, deps))
		}
	} else {
		var reconciled bool
		reconciled, recoverErr = wsadmission.ReconcileManagedCheckpointUse(control, store, original, deps)
		if reconciled && recoverErr == nil {
			_, observeErr = qualification.QualifyCheckpoint(control, store, original)
		}
	}
	if observeErr == nil && recoverErr == nil {
		_, observeErr = removalhead.Reconcile(control, store, original, deps)
	}
	if observeErr != nil && !wspending.PendingError(observeErr) {
		return description, errors.Join(observeErr, recoverErr)
	}
	// Description validates its own fresh inventory: another attempt may have
	// registered since reconciliation.
	description, err = checkpointdescription.DescribeLoadedCheckpoint(control, original)
	return description, errors.Join(observeErr, recoverErr, err)
}
