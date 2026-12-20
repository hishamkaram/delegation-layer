package checkpoint

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
)

// Checkpoint states derived from committed records. Pending means no
// qualified receipt is committed yet.
const (
	CheckpointPending = "pending"
)

// CheckpointDescription is derived from committed checkpoint records only.
// Usable means a qualified checkpointed receipt and no registered removal
// attempt; it is metadata, not proof that the owned ref is still present.
// SnapshotRef and CommitOID name a stored candidate, which may remain for
// cleanup after an unavailable creation.
type CheckpointDescription struct {
	ID          string                        `json:"id"`
	Selection   string                        `json:"selection"`
	WorkspaceID string                        `json:"workspace_id,omitempty"`
	Cwd         string                        `json:"cwd,omitempty"`
	CwdBase64   string                        `json:"cwd_base64,omitempty"`
	State       string                        `json:"state"`
	ReasonCode  string                        `json:"reason_code,omitempty"`
	SnapshotRef string                        `json:"snapshot_ref,omitempty"`
	CommitOID   string                        `json:"commit_oid,omitempty"`
	Usable      bool                          `json:"usable"`
	Removal     *CheckpointRemovalDescription `json:"removal,omitempty"`
}

// CheckpointRemovalDescription is one registered removal attempt. The
// containing field selects it: CheckpointDescription.Removal is the latest
// attempt, and ObserveCheckpointRemoval's selected result is the requested
// one. Attempts counts every registered attempt of the validated inventory;
// it is never the described attempt's sequence.
type CheckpointRemovalDescription struct {
	OperationID string `json:"operation_id"`
	Attempts    uint64 `json:"attempts"`
	State       string `json:"state"`
	ReasonCode  string `json:"reason_code,omitempty"`
}

// DescribeCheckpoint reads only committed creation/removal metadata. Unlike
// ObserveCheckpoint it never qualifies, redrives, schedules or recovers a helper.
func DescribeCheckpoint(ctx context.Context, store *taskdir.Store, id string) (description CheckpointDescription, resultErr error) {
	operation, err := wsbinding.LoadCheckpointCreationReport(ctx, store, id)
	if err != nil {
		return description, err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	return DescribeLoadedCheckpoint(ctx, operation)
}

// ListCheckpoints describes checkpoint creations after the cursor in ID order
// from committed metadata. It never closes, fences, recovers or submits an
// operation. Only an operation directory whose request record is cleanly
// absent is skipped; every later load error is a fault.
func ListCheckpoints(ctx context.Context, store *taskdir.Store, after string, limit int) (page []CheckpointDescription, cursor string, resultErr error) {
	if limit < 1 {
		return nil, "", task.ErrInvalidPermit
	}
	ids, err := store.WorkspaceOperationIDs(ctx)
	if err != nil {
		return nil, "", err
	}
	page = []CheckpointDescription{}
	for _, id := range ids {
		if id <= after {
			continue
		}
		description, listed, describeErr := listedCheckpoint(ctx, store, id)
		if describeErr != nil {
			return nil, "", describeErr
		}
		if !listed {
			continue
		}
		if len(page) == limit {
			return page, page[len(page)-1].ID, nil
		}
		page = append(page, description)
	}
	return page, "", nil
}

func listedCheckpoint(ctx context.Context, store *taskdir.Store, id string) (description CheckpointDescription, listed bool, resultErr error) {
	present, err := workspaceoperation.OperationRequestPresent(ctx, store, id)
	if err != nil || !present {
		return description, false, err
	}
	operation, err := workspaceoperation.LoadOperationReport(ctx, store, id)
	if err != nil {
		return description, false, err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	if operation.Request().Kind != workspace.OperationCheckpoint {
		return description, false, nil
	}
	if err = wsbinding.ValidateCheckpointCreation(operation.Request()); err != nil {
		return description, false, err
	}
	description, err = DescribeLoadedCheckpoint(ctx, operation)
	return description, err == nil, err
}

// DescribeLoadedCheckpoint projects committed creation and removal records. It
// reads only the original's records; a missing receipt is pending, never
// inferred from closure. A refused removal history or any read fault returns
// no description. It reads through a report handle: it issues no durability
// barrier, and its result authorizes no durable change.
func DescribeLoadedCheckpoint(ctx context.Context, operation *workspaceoperation.Operation) (CheckpointDescription, error) {
	operation = operation.Reporting()
	request := operation.Request()
	description := CheckpointDescription{
		ID: request.OperationID, Selection: request.Checkpoint.Kind, WorkspaceID: request.WorkspaceID,
		Cwd: request.Checkpoint.Cwd, State: CheckpointPending,
	}
	receipt, err := operation.CheckpointReceipt(ctx)
	if err == nil {
		description.State, description.ReasonCode = receipt.Status, receipt.ReasonCode
	} else if !task.RecordAbsent(err) {
		return CheckpointDescription{}, err
	}
	candidate, err := operation.CheckpointCandidate(ctx)
	if err == nil {
		description.SnapshotRef, description.CommitOID = candidate.SnapshotRef, candidate.CommitOID
	} else if !task.RecordAbsent(err) {
		return CheckpointDescription{}, err
	}
	attempts, err := operation.CheckpointRemovalAttempts(ctx)
	if err != nil {
		return CheckpointDescription{}, err
	}
	if err = wsbinding.RequireCheckpointRemovalHistory(ctx, operation, attempts); err != nil {
		return CheckpointDescription{}, err
	}
	description.Usable = description.State == checkpointcontract.CheckpointCheckpointed && len(attempts) == 0
	if len(attempts) == 0 {
		return description, nil
	}
	head := attempts[len(attempts)-1]
	removal := &CheckpointRemovalDescription{OperationID: head.OperationID, Attempts: uint64(len(attempts))}
	if err = DescribeCheckpointRemovalState(ctx, operation, head, removal); err != nil {
		return CheckpointDescription{}, err
	}
	description.Removal = removal
	return description, nil
}

// DescribeCheckpointRemovalState projects attempt's committed receipt: its
// validated disposition, or pending only after a clean receipt absence. Any
// other read fault leaves the state unset and is returned whole.
func DescribeCheckpointRemovalState(ctx context.Context, original *workspaceoperation.Operation, attempt checkpointcontract.CheckpointRemovalReference, removal *CheckpointRemovalDescription) error {
	receipt, err := original.CheckpointRemovalReceipt(ctx, attempt)
	if task.RecordAbsent(err) {
		removal.State = CheckpointPending
		return nil
	}
	if err != nil {
		return err
	}
	removal.State, removal.ReasonCode = receipt.Status, receipt.ReasonCode
	return nil
}
