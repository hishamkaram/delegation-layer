package guardianworkspace

import (
	"context"
	"errors"

	workspacesubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"

	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"

	"github.com/hishamkaram/delegation-layer/internal/app/workspaceuse"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspacequalification "github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/qualification"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
)

func Reconcile(store *taskdir.Store, parsed runnerargs.Values, resolve func() workspacesubmission.OperationOptions) (resultErr error) {
	ctx, cancel := context.WithTimeout(context.Background(), workspace.DefaultBudget)
	defer cancel()
	var workspaceID string
	var err error
	if !parsed.WorkspaceOperation {
		workspaceID, err = resolveWorkspace(ctx, store, parsed)
		if err != nil || workspaceID == "" {
			return err
		}
	}
	options := resolve()
	resources := workspaceuse.Borrow(store)
	defer func() { resultErr = errors.Join(resultErr, resources.CloseAfter(resultErr)) }()
	if parsed.WorkspaceOperation {
		workspaceID, err = resolveWorkspace(ctx, store, parsed)
		if err != nil || workspaceID == "" {
			return err
		}
	}
	return resources.Reconcile(ctx, workspaceID, options)
}

func resolveWorkspace(ctx context.Context, store *taskdir.Store, parsed runnerargs.Values) (id string, resultErr error) {
	if parsed.WorkspaceOperation {
		operation, err := workspaceoperation.LoadOperation(ctx, store, parsed.TaskID)
		if err != nil {
			return "", err
		}
		defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
		// Ordinary checkpoints and removals own no workspace use. Their
		// coordinator finalizer only publishes the qualified receipt.
		if operation.Request().WorkspaceID == "" {
			return "", workspacequalification.FinalizeCheckpoint(ctx, store, operation)
		}
		return operation.Request().WorkspaceID, nil
	}
	td, err := store.OpenTask(parsed.TaskID)
	if err != nil {
		return "", err
	}
	defer func() { resultErr = errors.Join(resultErr, td.Close()) }()
	request, _, err := td.PreparedRecords()
	if err != nil {
		return "", err
	}
	if request.Workspace == nil {
		return "", nil
	}
	return request.Workspace.ID, nil
}
