package admission

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wsrecovery "github.com/hishamkaram/delegation-layer/internal/workspaces/admission/recovery"
	wscapture "github.com/hishamkaram/delegation-layer/internal/workspaces/capture"
	wscheckout "github.com/hishamkaram/delegation-layer/internal/workspaces/checkout"
	wsdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

// PrepareContinuation checks, before provider preparation, that the checkout
// exists and is free or already held by the requested successor. Dispatch
// repeats the reservation check under its own owner lease before creating it.
// successorID is the ID the caller chose, or empty.
func PrepareContinuation(ctx context.Context, store *taskdir.Store, predecessor taskspec.TaskRecord, successorID string, deps wssubmission.OperationOptions) (response *wsdescription.Description, resultErr error) {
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
	availabilityErr := continuationAvailable(ctx, store, resource, deps, predecessor, successorID)
	description, describeErr := wsdescription.Describe(ctx, resource)
	return &description, errors.Join(availabilityErr, describeErr)
}

func continuationAvailable(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, deps wssubmission.OperationOptions, predecessor taskspec.TaskRecord, successorID string) error {
	if _, err := resource.Release(ctx); err == nil {
		return workspace.ErrReleased
	} else if !task.RecordAbsent(err) {
		return err
	}
	held, err := heldBySuccessor(ctx, store, resource, successorID)
	if err != nil {
		return err
	}
	if !held {
		if err = wscapture.ReconcileUse(ctx, store, resource, deps); err != nil {
			return err
		}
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

// heldBySuccessor reports whether this continuation repeats one that already
// saved its task and holds the workspace. Waiting for that use to end would
// never finish, because only this retry can complete the task. Dispatch still
// compares the whole request before it touches the task.
func heldBySuccessor(ctx context.Context, store *taskdir.Store, resource *workspaceresource.Resource, successorID string) (bool, error) {
	if successorID == "" {
		return false, nil
	}
	reservation, err := resource.Reservation(ctx)
	if task.RecordAbsent(err) {
		return false, nil
	}
	if err != nil || reservation.Subject.Kind != usecontract.SubjectAdmission || reservation.Subject.ID != successorID {
		return false, err
	}
	return wsrecovery.HeldBySavedTask(ctx, store, resource, reservation)
}
