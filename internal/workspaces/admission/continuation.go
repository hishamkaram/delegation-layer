package admission

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wscapture "github.com/hishamkaram/delegation-layer/internal/workspaces/capture"
	wscheckout "github.com/hishamkaram/delegation-layer/internal/workspaces/checkout"
	wsdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

// PrepareContinuation checks resource availability before provider
// preparation can read a deleted or still-busy checkout. Dispatch repeats the
// reservation check under its own owner lease before creating the successor.
func PrepareContinuation(ctx context.Context, store *taskdir.Store, predecessor taskspec.TaskRecord, deps wssubmission.OperationOptions) (response *wsdescription.Description, resultErr error) {
	resource, err := workspaceresource.LoadResource(ctx, store, predecessor.Workspace.ID)
	if err != nil {
		return nil, err
	}
	held := &Admission{resource: resource}
	defer func() { resultErr = errors.Join(resultErr, held.closeAfter(store, resultErr)) }()
	owner, err := resource.TryAcquireUseOwner(ctx)
	held.owner = owner
	if wspending.UseOwnerContended(err) {
		return &wsdescription.Description{ID: resource.Request().WorkspaceID, Isolation: "git-worktree", State: "busy", EvidenceState: "unknown", NextAction: "watch_workspace"}, workspace.ErrBusy
	}
	if err != nil {
		return nil, err
	}
	availabilityErr := continuationAvailable(ctx, store, resource, deps, predecessor)
	description, describeErr := wsdescription.Describe(ctx, resource)
	return &description, errors.Join(availabilityErr, describeErr)
}

func continuationAvailable(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, deps wssubmission.OperationOptions, predecessor taskspec.TaskRecord) error {
	if _, err := resource.Release(ctx); err == nil {
		return workspace.ErrReleased
	} else if !task.RecordAbsent(err) {
		return err
	}
	if err := wscapture.ReconcileUse(ctx, store, resource, deps); err != nil {
		return err
	}
	checkout, err := wscheckout.RegisteredExecutionCheckout(ctx, resource)
	if err != nil {
		return err
	}
	if checkout.Workdir != predecessor.CanonicalCwd {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
