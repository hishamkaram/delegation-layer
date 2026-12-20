// Package result authenticates operation results and classifies their persisted failures.
package result

import (
	"context"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	wsclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	journalread "github.com/hishamkaram/delegation-layer/internal/workspaces/internal/journal"
)

func AcceptedOperation(ctx context.Context, store *taskdir.Store, operation *workspaceoperation.Operation) (workspace.OperationResult, guardianclosure.ClosureProof, error) {
	if err := wsbinding.ValidateStored(ctx, store, operation); err != nil {
		return workspace.OperationResult{}, guardianclosure.ClosureProof{}, err
	}
	proof, err := wsclosure.OperationClosed(ctx, operation)
	if err != nil {
		return workspace.OperationResult{}, proof, err
	}
	return acceptedClosedWorkspaceOperation(ctx, store, operation, proof, journalread.Acting())
}

// The caller authenticates the stored action request and supplies canonical
// closure. Recovery and read-only observation share this result policy; a
// report passes a report handle and report loaders.
func acceptedClosedWorkspaceOperation(ctx context.Context, store *taskdir.Store, operation *workspaceoperation.Operation, proof guardianclosure.ClosureProof, loaders journalread.Loaders) (workspace.OperationResult, guardianclosure.ClosureProof, error) {
	if wsclosure.LaunchedNothing(proof) {
		return workspace.OperationResult{}, proof, lifetimerecord.ErrLifetimeUnlaunched
	}
	result, err := operation.Result(ctx)
	if task.RecordAbsent(err) {
		return result, proof, ErrOperationResultUnavailable
	}
	if err != nil {
		return result, proof, err
	}
	for _, artifact := range result.Artifacts {
		if err = validateArtifact(ctx, store, operation.Request().OperationID, artifact, loaders); err != nil {
			// A result whose artifacts do not validate is no result at all.
			return workspace.OperationResult{}, proof, err
		}
	}
	if result.Status != "succeeded" {
		return result, proof, &OperationError{operationID: operation.Request().OperationID, reason: result.ReasonCode}
	}
	if !wsclosure.AdmitsSuccess(proof) {
		// A success the closure does not admit is no result at all; callers
		// must not see or project the rejected candidate.
		return workspace.OperationResult{}, proof, ErrOperationResultUnavailable
	}
	return result, proof, nil
}

// ReportedOperation applies AcceptedOperation's result policy to committed
// records only. Without committed closure evidence the operation is pending.
func ReportedOperation(ctx context.Context, store *taskdir.Store, operation *workspaceoperation.Operation) (workspace.OperationResult, error) {
	if err := wsbinding.ValidateWith(ctx, store, operation, journalread.Report()); err != nil {
		return workspace.OperationResult{}, err
	}
	proof, err := wsclosure.ReportOperationProof(ctx, operation)
	if err != nil {
		return workspace.OperationResult{}, err
	}
	result, _, err := acceptedClosedWorkspaceOperation(ctx, store, operation, proof, journalread.Report())
	return result, err
}
