package worker

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspacegit "github.com/hishamkaram/delegation-layer/internal/workspace/git"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	wscheckout "github.com/hishamkaram/delegation-layer/internal/workspaces/checkout"
)

// runCheckpointAction executes one authenticated checkpoint helper inside the
// worker's supervised scope. Creation persists and verifies its immutable
// candidate before publishing exactly the stored payload; no commit or ref is
// written before that candidate. Removal deletes only the candidate's owned
// ref. The guardian-qualified receipt, not this result, is the disposition.
func runCheckpointAction(ctx context.Context, store *taskdir.Store, operation *workspaceoperation.Operation, git workspacegit.Git) error {
	if err := wsbinding.ValidateCheckpointAction(ctx, store, operation); err != nil {
		return err
	}
	request := operation.Request()
	if request.Kind == workspace.OperationCheckpointRemove {
		return removeCheckpointRef(ctx, store, request, git)
	}
	scratch := workspaceoperation.ScratchPath(store.Root, request.OperationID)
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		return err
	}
	var prepared checkpointcontract.CheckpointCandidate
	var err error
	if request.Checkpoint.Kind == workspace.CheckpointManaged {
		prepared, err = prepareManagedCheckpoint(ctx, store, operation, git, scratch)
	} else {
		prepared, err = prepareOrdinaryCheckpoint(ctx, operation, git, scratch)
	}
	if err != nil {
		return err
	}
	if err = operation.RecordCheckpointCandidate(ctx, prepared); err != nil {
		return err
	}
	stored, err := operation.CheckpointCandidate(ctx)
	if err != nil {
		return err
	}
	if err = wscheckout.VerifyRepositoryIdentity(stored.Target.Source); err != nil {
		return err
	}
	return git.PublishCheckpoint(ctx, request, operation.Digest(), stored)
}

// prepareOrdinaryCheckpoint revalidates the selected directory's physical
// identity before resolving Git, then pins the actual common directory.
func prepareOrdinaryCheckpoint(ctx context.Context, operation *workspaceoperation.Operation, git workspacegit.Git, scratch string) (checkpointcontract.CheckpointCandidate, error) {
	selection := *operation.Request().Checkpoint
	if selection.CwdIdentity == nil {
		return checkpointcontract.CheckpointCandidate{}, taskfault.ErrIdentityMismatch
	}
	if err := wscheckout.RejectUnmanagedPath(selection.Cwd); err != nil {
		return checkpointcontract.CheckpointCandidate{}, err
	}
	if err := wscheckout.VerifyDirectoryIdentity(selection.Cwd, *selection.CwdIdentity); err != nil {
		return checkpointcontract.CheckpointCandidate{}, err
	}
	target, err := git.ResolveOrdinaryCheckpointTarget(ctx, selection.Cwd)
	if err != nil {
		return checkpointcontract.CheckpointCandidate{}, err
	}
	if target.Source, err = pinCommonDirectory(target.Source); err != nil {
		return checkpointcontract.CheckpointCandidate{}, err
	}
	return git.PrepareOrdinaryCheckpoint(ctx, operation.Request(), operation.Digest(), target, scratch)
}

// prepareManagedCheckpoint observes the managed checkout only while this
// checkpoint holds its reservation and the registered topology still holds.
func prepareManagedCheckpoint(ctx context.Context, store *taskdir.Store, operation *workspaceoperation.Operation, git workspacegit.Git, scratch string) (candidate checkpointcontract.CheckpointCandidate, resultErr error) {
	request := operation.Request()
	resource, err := workspaceresource.LoadResource(ctx, store, request.WorkspaceID)
	if err != nil {
		return candidate, err
	}
	defer func() { resultErr = errors.Join(resultErr, resource.Close()) }()
	reservation, err := resource.Reservation(ctx)
	if err != nil {
		return candidate, err
	}
	if reservation.Subject != (usecontract.Subject{Kind: usecontract.SubjectOperation, ID: request.OperationID, SHA256: operation.Digest()}) {
		return candidate, taskfault.ErrIdentityMismatch
	}
	checkout, err := wscheckout.RegisteredCheckout(ctx, resource)
	if err != nil {
		return candidate, err
	}
	return git.PrepareManagedCheckpoint(ctx, request, operation.Digest(), checkout, scratch)
}

// removeCheckpointRef deletes the original candidate's owned ref in its pinned
// common directory; no source checkout is needed. The original is closed
// before any attempt is registered, so an absent candidate is final and there
// is nothing to remove.
func removeCheckpointRef(ctx context.Context, store *taskdir.Store, request workspace.OperationRequest, git workspacegit.Git) (resultErr error) {
	original, err := workspaceoperation.LoadOperation(ctx, store, request.Subject.ID)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, original.Close()) }()
	candidate, err := original.CheckpointCandidate(ctx)
	if task.RecordAbsent(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = wscheckout.VerifyRepositoryIdentity(candidate.Target.Source); err != nil {
		return err
	}
	_, err = git.RemoveCheckpoint(ctx, request.RootID, candidate)
	return err
}
