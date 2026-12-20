package removal

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	wsacknowledgement "github.com/hishamkaram/delegation-layer/internal/workspaces/acknowledgement"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	wsresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

// Register creates a fresh removal request outside the
// original's lock, registers it after expectedHead and submits only that
// registered request. A lost race leaves its own request unreferenced and
// never submitted, and reports the winner's state instead.
func Register(ctx context.Context, store *taskdir.Store, original *workspaceoperation.Operation, deps wssubmission.OperationOptions, expectedHead uint64, budget time.Duration) (ack wsacknowledgement.ActionAcknowledgement, resultErr error) {
	spec := wssubmission.OperationSpec{Kind: workspace.OperationCheckpointRemove, Subject: wsbinding.CheckpointRemovalSubject(original), Budget: budget}
	removal, err := wssubmission.OpenHelper(ctx, store, deps, "", spec)
	if err != nil {
		return ack, err
	}
	defer func() { resultErr = errors.Join(resultErr, removal.Close()) }()
	return registerOpenedCheckpointRemoval(ctx, store, original, removal, deps, expectedHead)
}

// registerOpenedCheckpointRemoval registers removal after expectedHead and
// submits it, or, when it lost the race, reports the winner's state.
func registerOpenedCheckpointRemoval(ctx context.Context, store *taskdir.Store, original, removal *workspaceoperation.Operation, deps wssubmission.OperationOptions, expectedHead uint64) (wsacknowledgement.ActionAcknowledgement, error) {
	var ack wsacknowledgement.ActionAcknowledgement
	_, _, err := original.RegisterCheckpointRemoval(ctx, removal, expectedHead)
	if lostCheckpointRemovalRace(err) {
		winner, observeErr := Reconcile(ctx, store, original, deps)
		if winner.Count != 0 {
			ack = wsacknowledgement.ConfirmedAction(winner.Attempt.OperationID)
		}
		if observeErr == nil && winner.Receipt != nil && winner.Receipt.Status == checkpointcontract.CheckpointUnavailable {
			observeErr = wsresult.NewOperationError(winner.Receipt.Attempt.OperationID, winner.Receipt.ReasonCode)
		}
		return ack, observeErr
	}
	if err != nil {
		return ack, err
	}
	ack = wsacknowledgement.ConfirmedAction(removal.Request().OperationID)
	if err = wssubmission.ScheduleExistingOperation(ctx, store, removal, deps); err != nil {
		return ack, err
	}
	return ack, workspace.ErrPending
}

// lostCheckpointRemovalRace reports a registration refused only because
// another attempt won: every cause is that head change. A refusal joined with
// a failed proof of the records that decided it, or with any other fault, is
// not a lost race, and its error is returned instead of reconciling the winner.
func lostCheckpointRemovalRace(err error) bool {
	return prooferr.DecisionIs(err, workspaceoperation.ErrCheckpointRemovalHeadChanged) &&
		prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, os.ErrExist) })
}
