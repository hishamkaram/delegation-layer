package removal

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	removalhead "github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/internal/removal"
	checkpointdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description/checkpoint"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

// ObserveCheckpointRemoval observes one acknowledged removal attempt, named
// by its operation ID, beside the checkpoint's current metadata. The attempt
// is authenticated against the original journal before any effect: selected
// is nil until then and afterwards always names that attempt, through later
// history, runtime, receipt or close faults. The registered history is
// validated before any effect. A historical attempt is read from its
// committed receipt only. The selected attempt is advanced, through the same
// owner as ObserveCheckpoint, only while it heads the inventory read here; an
// attempt registered later is never advanced by this call. current is the
// fresh validated description, whose Removal is the latest attempt; both
// Attempts count that same inventory. A failed current description is zero.
func ObserveCheckpointRemoval(ctx context.Context, store *taskdir.Store, deps wssubmission.OperationOptions, checkpointID, operationID string) (current checkpointdescription.CheckpointDescription, selected *checkpointdescription.CheckpointRemovalDescription, resultErr error) {
	control, cancel := wssubmission.Control(ctx, deps)
	defer cancel()
	original, err := wsbinding.LoadCheckpointCreation(control, store, checkpointID)
	if err != nil {
		return current, nil, err
	}
	defer func() { resultErr = errors.Join(resultErr, original.Close()) }()
	attempt, err := authenticateCheckpointRemoval(control, store, original, operationID)
	if attempt.OperationID != "" {
		selected = &checkpointdescription.CheckpointRemovalDescription{OperationID: attempt.OperationID}
	}
	if err != nil {
		return current, selected, err
	}
	attempts, err := checkpointRemovalInventoryWith(control, original, attempt)
	if err != nil {
		return current, selected, err
	}
	var observeErr error
	if attempt.Sequence == uint64(len(attempts)) {
		_, observeErr = removalhead.AdvanceHead(control, store, original, deps, attempts)
	}
	observeErr = errors.Join(observeErr, checkpointdescription.DescribeCheckpointRemovalState(control, original, attempt, selected))
	if observeErr != nil && !wspending.PendingError(observeErr) {
		return current, selected, observeErr
	}
	current, err = checkpointdescription.DescribeLoadedCheckpoint(control, original)
	if err == nil && current.Removal != nil {
		selected.Attempts = current.Removal.Attempts
	}
	return current, selected, errors.Join(observeErr, err)
}

// authenticateCheckpointRemoval proves operationID names a registered
// removal attempt of original through the canonical registration owner,
// which binds the request's kind, subject and digest to its reference. It
// only reads. A failed load or authentication returns a zero reference; an
// authenticated reference is returned even when closing its request handle
// then fails, joined with that close error.
func authenticateCheckpointRemoval(ctx context.Context, store *taskdir.Store, original *workspaceoperation.Operation, operationID string) (checkpointcontract.CheckpointRemovalReference, error) {
	removal, err := workspaceoperation.LoadOperation(ctx, store, operationID)
	if err != nil {
		return checkpointcontract.CheckpointRemovalReference{}, err
	}
	attempt, err := wsbinding.RegisteredCheckpointRemoval(ctx, original, removal)
	return attempt, errors.Join(err, removal.Close())
}

// checkpointRemovalInventoryWith reads original's attempts with a validated
// history. The journal only appends, so the authenticated attempt keeps its
// sequence in every later inventory; anything else is an evidence fault.
func checkpointRemovalInventoryWith(ctx context.Context, original *workspaceoperation.Operation, attempt checkpointcontract.CheckpointRemovalReference) ([]checkpointcontract.CheckpointRemovalReference, error) {
	attempts, err := original.CheckpointRemovalAttempts(ctx)
	if err != nil {
		return nil, err
	}
	if attempt.Sequence == 0 || attempt.Sequence > uint64(len(attempts)) || attempts[attempt.Sequence-1] != attempt {
		return nil, task.ErrEvidenceFault
	}
	if err = wsbinding.RequireCheckpointRemovalHistory(ctx, original, attempts); err != nil {
		return nil, err
	}
	return attempts, nil
}
