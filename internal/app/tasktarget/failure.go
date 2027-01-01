package tasktarget

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/targetabsence"
)

// Classify returns the store's classification of a failure to reach
// task id. A task that retention retired is the public task_pruned fact, and
// an unreadable retirement record stays its evidence fault; every other error,
// including absence of a task that was never retired, is returned unchanged.
func Classify(ctx context.Context, store *taskdir.Store, id string, cause error) error {
	classified, _ := Failure(ctx, store, id, cause)
	return classified
}

// Failure reports the classified failure and whether it replaced
// cause, so callers never project a retirement-evidence fault as absence.
func Failure(ctx context.Context, store *taskdir.Store, id string, cause error) (error, bool) {
	if fact, pruned := prunedFact(id, cause); pruned {
		// A writer under its own exclusion already classified the retirement.
		return fact, true
	}
	if cause == nil || store == nil {
		return cause, false
	}
	classified, changed := store.ClassifyTaskTargetFailure(ctx, id, cause)
	if !changed {
		return cause, false
	}
	if fact, pruned := prunedFact(id, classified); pruned {
		return fact, true
	}
	return classified, true
}

// ReadError projects an error already classified by a task-storage
// reader. Only a pure ErrTaskPruned qualifies; a joined fault stays a fault.
func ReadError(id string, err error) error {
	if fact, pruned := prunedFact(id, err); pruned {
		return fact
	}
	return err
}

func prunedFact(id string, classified error) (*controlfact.ControlFactError, bool) {
	if !taskretirement.PrunedOnly(classified) {
		return nil, false
	}
	return &controlfact.ControlFactError{ResourceKind: "task", ResourceID: id, FactKind: "task_record", Name: "tasks/" + id, ReasonCode: "task_pruned", NextAction: "none", Message: "Retention removed the history of task " + id + ", so its records can no longer be read.", Cause: classified}, true
}

// LocalError names the target of a command whose task could not be opened: a
// retired task, an inspection, or no task at all. Any other fault is returned
// unchanged.
func LocalError(ctx context.Context, store *taskdir.Store, id, command string, cause error) error {
	if classified, changed := Failure(ctx, store, id, cause); changed {
		return classified
	}
	if !task.RecordAbsent(cause) {
		return cause
	}
	ids, err := store.InspectionOperationIDs(ctx)
	if err != nil {
		return errors.Join(cause, err)
	}
	for _, candidate := range ids {
		if candidate == id {
			if command != "settle" {
				return &controlfact.ControlFactError{ResourceKind: "inspection", ResourceID: id, FactKind: "target_kind", Name: "inspection", ReasonCode: "inspection_not_task", NextAction: "inspect_inspection", Message: "ID " + id + " names a provider inspection, not a task. Check the task ID.", Cause: cause}
			}
			return &controlfact.ControlFactError{ResourceKind: "inspection", ResourceID: id, FactKind: "target_kind", Name: "inspection", ReasonCode: "inspection_requires_kind", NextAction: "settle_with_kind_inspection", Message: "ID " + id + " names a provider inspection, not a task. Run delegate settle again with --kind inspection.", Cause: cause}
		}
	}
	return targetabsence.Task(store, id, cause)
}
