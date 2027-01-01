// Package targetabsence decides whether a state root has no entry with the ID
// that a caller named, so a wrong ID never reads as damaged evidence.
package targetabsence

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/workspacepath"
)

// Reason codes of a missing target. Programs read them as the control fact's
// reason_code.
const (
	TaskNotFound       = "task_not_found"
	WorkspaceNotFound  = "workspace_not_found"
	OperationNotFound  = "workspace_operation_not_found"
	CheckpointNotFound = "checkpoint_not_found"
	RemoteTaskNotFound = "remote_task_not_found"
)

const listBudget = time.Second

// Task returns the missing-task fact when cause is an absence and the root has
// no entry with that ID. Damage inside an existing task keeps its own cause.
func Task(store *taskdir.Store, id string, cause error) error {
	if undecided(cause) {
		return cause
	}
	exists, err := store.TaskEntryExists(id)
	if err != nil {
		return errors.Join(cause, err)
	}
	if exists {
		return cause
	}
	return MissingTask(id, cause)
}

// MissingTask builds the fact for a caller that already established it.
func MissingTask(id string, cause error) error {
	return &controlfact.ControlFactError{ResourceKind: "task", ResourceID: id, FactKind: "task_record", Name: "tasks/" + id, ReasonCode: TaskNotFound, NextAction: "check_task_id", OnlyWhole: true, Message: "This state root has no task with ID " + id + ". Check the task ID and --root.", Cause: cause}
}

// RemoteTask does the same for a task on another device, which this root knows
// by its origin reference.
func RemoteTask(references interface {
	RemoteReferenceExists(id string) (bool, error)
}, id string, cause error,
) error {
	if undecided(cause) {
		return cause
	}
	exists, err := references.RemoteReferenceExists(id)
	if err != nil {
		return errors.Join(cause, err)
	}
	if exists {
		return cause
	}
	return &controlfact.ControlFactError{ResourceKind: "remote_task", ResourceID: id, FactKind: "remote_reference", Name: "remote-refs/" + id, ReasonCode: RemoteTaskNotFound, NextAction: "check_task_id", OnlyWhole: true, Message: "This state root has no remote task with ID remote:" + id + ". Run delegate remote list to see the saved ones, and check --root.", Cause: cause}
}

// Workspace does the same for a managed workspace.
func Workspace(ctx context.Context, store *taskdir.Store, id string, cause error) error {
	return listed(ctx, store.WorkspaceResourceIDs, id, cause, &controlfact.ControlFactError{
		ResourceKind: "workspace", ResourceID: id, FactKind: "workspace_record", Name: "workspaces/" + id, ReasonCode: WorkspaceNotFound, NextAction: "check_workspace_id", OnlyWhole: true,
		Message: "This state root has no managed workspace with ID " + id + ". Run delegate workspace list to see the saved ones, and check --root.",
	})
}

// Checkpoint does the same for a checkpoint.
func Checkpoint(ctx context.Context, store *taskdir.Store, id string, cause error) error {
	return listed(ctx, store.WorkspaceOperationIDs, id, cause, &controlfact.ControlFactError{
		ResourceKind: "checkpoint", ResourceID: id, FactKind: "checkpoint_record", Name: workspacepath.OperationsDirectory + "/" + id, ReasonCode: CheckpointNotFound, NextAction: "check_checkpoint_id", OnlyWhole: true,
		Message: "This state root has no checkpoint with ID " + id + ". Run delegate checkpoint list to see the saved ones, and check --root.",
	})
}

// Operation does the same for a workspace operation that the caller selected.
func Operation(ctx context.Context, store *taskdir.Store, id string, cause error) error {
	return listed(ctx, store.WorkspaceOperationIDs, id, cause, &controlfact.ControlFactError{
		ResourceKind: "workspace_operation", ResourceID: id, FactKind: "operation_record", Name: workspacepath.OperationsDirectory + "/" + id, ReasonCode: OperationNotFound, NextAction: "check_operation_id", OnlyWhole: true,
		Message: "This state root has no workspace operation with ID " + id + ". Check the ID given with --operation and --root.",
	})
}

func listed(ctx context.Context, list func(context.Context) ([]string, error), id string, cause error, missing *controlfact.ControlFactError) error {
	if undecided(cause) {
		return cause
	}
	// A command that spent its own observation time still gets the one listing
	// that tells a wrong ID from damage.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), listBudget)
	defer cancel()
	ids, err := list(ctx)
	if err != nil {
		return errors.Join(cause, err)
	}
	if slices.Contains(ids, id) {
		return cause
	}
	missing.Cause = cause
	return missing
}

// undecided leaves every other fault, and a target already named, alone.
func undecided(cause error) bool {
	return Of(cause) != nil || !task.RecordAbsent(cause)
}

// Of returns the missing-target fact when it explains the whole error.
func Of(err error) *controlfact.ControlFactError {
	var fact *controlfact.ControlFactError
	if !errors.As(err, &fact) {
		return nil
	}
	switch fact.ReasonCode {
	case TaskNotFound, WorkspaceNotFound, OperationNotFound, CheckpointNotFound, RemoteTaskNotFound:
		if prooferr.Explains(fact, err) {
			return fact
		}
	}
	return nil
}
