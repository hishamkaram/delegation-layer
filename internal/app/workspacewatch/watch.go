package workspacewatch

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/targetabsence"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	workspaceadmission "github.com/hishamkaram/delegation-layer/internal/workspaces/admission"
	workspacecapture "github.com/hishamkaram/delegation-layer/internal/workspaces/capture"
	workspaceoutcome "github.com/hishamkaram/delegation-layer/internal/workspaces/outcome"
	workspacepending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

func Budget(action string, watch, operationBudget time.Duration) time.Duration {
	if action != "status" {
		return operationBudget
	}
	if watch == 0 {
		return time.Second
	}
	return watch
}

func Watch(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, options workspacesubmission.OperationOptions, operationID string, watch time.Duration) (resultErr error) {
	defer func() { resultErr = workspacepending.PendingAtDeadline(ctx, resultErr) }()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := Observe(ctx, store, resource, options, operationID)
		if startcontention.Only(err) {
			// The work is still to be submitted once that supervisor is ready.
			err = errors.Join(workspace.ErrPending, err)
		}
		if err == nil || !errors.Is(err, workspace.ErrPending) || !workspacepending.PendingError(err) || watch == 0 {
			return err
		}
		if waitErr := workspaceadmission.WaitObservation(ctx); waitErr != nil {
			return errors.Join(workspace.ErrPending, waitErr)
		}
	}
}

func Observe(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, options workspacesubmission.OperationOptions, operationID string) (resultErr error) {
	useErr := workspacecapture.ReconcileUse(ctx, store, resource, options)
	if useErr != nil && (!errors.Is(useErr, workspace.ErrPending) || !workspacepending.PendingError(useErr)) {
		return useErr
	}
	if operationID == "" {
		return useErr
	}
	operation, err := workspaceoperation.LoadOperation(ctx, store, operationID)
	if err != nil {
		return errors.Join(useErr, targetabsence.Operation(ctx, store, operationID, err))
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	if operation.Request().WorkspaceID != resource.Request().WorkspaceID {
		return taskfault.ErrIdentityMismatch
	}
	return errors.Join(useErr, workspaceoutcome.OperationOutcome(ctx, store, operation))
}
