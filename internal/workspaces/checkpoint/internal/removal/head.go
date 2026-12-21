// Package removal registers and advances only the authenticated removal head.
package removal

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/qualification"
	actionselection "github.com/hishamkaram/delegation-layer/internal/workspaces/internal/selection"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

// Head is the reconciled state of a checkpoint's latest
// registered removal attempt. receipt is nil without any attempt or while the
// head is unfinished.
type Head struct {
	Count   uint64
	Attempt checkpointcontract.CheckpointRemovalReference
	Receipt *checkpointcontract.CheckpointRemovalReceipt
}

// Reconcile advances only the registered head attempt of a
// freshly read inventory. It never registers another attempt. The returned
// head names the attempt even when the history is refused, so an action keeps
// its acknowledgement with the fault.
func Reconcile(ctx context.Context, store *taskdir.Store, original *workspaceoperation.Operation, deps wssubmission.OperationOptions) (head Head, resultErr error) {
	attempts, err := original.CheckpointRemovalAttempts(ctx)
	if err != nil || len(attempts) == 0 {
		return head, err
	}
	head.Count, head.Attempt = uint64(len(attempts)), attempts[len(attempts)-1]
	if err = wsbinding.RequireCheckpointRemovalHistory(ctx, original, attempts); err != nil {
		return head, err
	}
	head.Receipt, err = AdvanceHead(ctx, store, original, deps, attempts)
	return head, err
}

// AdvanceHead advances the fixed head of attempts, an
// inventory whose history the caller has validated: an unfinished head is
// redriven with its original request, and a closed head receives its
// qualified receipt. Every registered request is authenticated before the
// head is ranked, because ranking may fence or reconcile its closure. An
// attempt registered after attempts was read is never advanced here.
func AdvanceHead(ctx context.Context, store *taskdir.Store, original *workspaceoperation.Operation, deps wssubmission.OperationOptions, attempts []checkpointcontract.CheckpointRemovalReference) (receipt *checkpointcontract.CheckpointRemovalReceipt, resultErr error) {
	removal, err := openCheckpointRemovalHead(ctx, store, original, attempts)
	if err != nil {
		return nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, removal.Close()) }()
	state, err := actionselection.Rank(ctx, removal)
	if err != nil {
		return nil, err
	}
	if state == actionselection.Unfinished {
		return nil, errors.Join(workspace.ErrPending, wssubmission.ScheduleExistingOperation(ctx, store, removal, deps))
	}
	qualified, err := qualification.QualifyRemoval(ctx, store, original, removal, attempts[len(attempts)-1])
	if err != nil {
		return nil, err
	}
	return &qualified, nil
}

// openCheckpointRemovalHead authenticates every registered attempt's request
// and retains only the head's handle. Each predecessor handle is closed before
// the head is opened, so any authentication or close fault leaves no head to
// rank.
func openCheckpointRemovalHead(ctx context.Context, store *taskdir.Store, original *workspaceoperation.Operation, attempts []checkpointcontract.CheckpointRemovalReference) (*workspaceoperation.Operation, error) {
	last := len(attempts) - 1
	for _, attempt := range attempts[:last] {
		predecessor, err := loadCheckpointRemovalAttempt(ctx, store, original, attempt)
		if err != nil {
			return nil, err
		}
		if err = predecessor.Close(); err != nil {
			return nil, err
		}
	}
	return loadCheckpointRemovalAttempt(ctx, store, original, attempts[last])
}

// loadCheckpointRemovalAttempt opens the exact removal request a registered
// reference names and binds it to the original checkpoint.
func loadCheckpointRemovalAttempt(ctx context.Context, store *taskdir.Store, original *workspaceoperation.Operation, attempt checkpointcontract.CheckpointRemovalReference) (*workspaceoperation.Operation, error) {
	removal, err := workspaceoperation.LoadOperation(ctx, store, attempt.OperationID)
	if err != nil {
		return nil, wsbinding.RequireCheckpointRemovalRecord(err)
	}
	request := removal.Request()
	if request.Kind != workspace.OperationCheckpointRemove || request.Subject != wsbinding.CheckpointRemovalSubject(original) || removal.Digest() != attempt.RequestSHA256 {
		return nil, prooferr.Classify(errors.Join(task.ErrEvidenceFault, taskfault.ErrIdentityMismatch), removal.Close())
	}
	return removal, nil
}
