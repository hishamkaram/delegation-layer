package closure

import (
	"context"
	"errors"
	"time"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	guardianrecovery "github.com/hishamkaram/delegation-layer/internal/guardian/recovery"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
)

// OperationClosed accepts the shared lifetime reader's canonical
// proofs. Conversation IDs and provider publication never grant reuse.
func OperationClosed(ctx context.Context, operation *workspaceoperation.Operation) (guardianclosure.ClosureProof, error) {
	proof, err := ReadOperationProof(ctx, operation)
	if !errors.Is(err, workspace.ErrPending) {
		return proof, err
	}
	if !time.Now().Before(operation.Deadline()) {
		_, fenceErr := operation.SealLifetimeUnlaunchedContext(ctx)
		var cleanup *taskdir.LifetimeOwnerCleanupError
		if errors.As(fenceErr, &cleanup) {
			return proof, fenceErr
		}
		if fenceErr == nil {
			return ReadOperationProof(ctx, operation)
		}
		// A permitted fence refusal may arrive joined with a failed proof
		// of the records that decided it; that refusal is unproven, so
		// recovery must not start from it.
		if errors.Is(fenceErr, prooferr.ErrUncertainDurability) {
			return proof, fenceErr
		}
		if !task.RecordAbsent(fenceErr) && !errors.Is(fenceErr, task.ErrLockBusy) && !prooferr.DecisionIs(fenceErr, task.ErrAlreadyStarted) && !prooferr.DecisionIs(fenceErr, task.ErrTerminalTask) && !errors.Is(fenceErr, lifetimerecord.ErrLifetimeDeadlineNotExpired) {
			return proof, fenceErr
		}
	}
	return recoverWorkspaceNativeClosure(ctx, operation)
}

func recoverWorkspaceNativeClosure(ctx context.Context, operation *workspaceoperation.Operation) (proof guardianclosure.ClosureProof, resultErr error) {
	owner, err := operation.TryAcquireLifetimeOwner(ctx)
	if owner != nil && err != nil {
		return proof, err
	}
	if wspending.UseOwnerContended(err) {
		return proof, workspace.ErrPending
	}
	if err != nil {
		return proof, err
	}
	defer func() { resultErr = owner.ReleaseWithError(resultErr) }()
	if _, err = operation.ReadLifetimeIntentContext(ctx); task.RecordAbsent(err) {
		return proof, workspace.ErrPending
	} else if err != nil {
		return proof, err
	}
	if err = guardianrecovery.ReconcileRecordsOwned(ctx, operation); err != nil {
		return proof, err
	}
	return workspaceNativeOperationProof(ctx, operation)
}

// workspaceNativeOperationProof proves the closure that recovery just
// reconciled. Release, forget and capture commit durable changes on the
// returned proof, so it is built only from records the store proved durable.
func workspaceNativeOperationProof(ctx context.Context, operation *workspaceoperation.Operation) (guardianclosure.ClosureProof, error) {
	durable, err := guardianclosure.ReadDurableClosureProof(ctx, operation)
	if guardianclosure.ProofPendingOnly(err) {
		return guardianclosure.ClosureProof{}, workspace.ErrPending
	}
	if err != nil {
		return guardianclosure.ClosureProof{}, err
	}
	return durable.Proof()
}
