package successorworkspace

import (
	"context"
	"errors"

	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/dispatchscope"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	workspaceadmission "github.com/hishamkaram/delegation-layer/internal/workspaces/admission"
	workspacedescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
)

func PrepareContinuationWorkspace(root string, options dispatchscope.DispatchOptions, predecessor taskspec.TaskRecord) (response *workspacedescription.Description, resultErr error) {
	return PrepareContinuationWorkspaceContext(context.Background(), root, options, predecessor, "")
}

func PrepareContinuationWorkspaceContext(ctx context.Context, root string, options dispatchscope.DispatchOptions, predecessor taskspec.TaskRecord, successorID string) (response *workspacedescription.Description, resultErr error) {
	if predecessor.Workspace == nil {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, workspace.DefaultBudget)
	defer cancel()
	store, err := options.OpenTaskStore(root, false)
	if err != nil {
		return nil, err
	}
	defer func() {
		if !taskdir.CleanupRetainsStore(resultErr, store) {
			resultErr = errors.Join(resultErr, store.Close())
		}
	}()
	deps := options.Workspace
	return workspaceadmission.PrepareContinuation(ctx, store, predecessor, successorID, deps)
}
