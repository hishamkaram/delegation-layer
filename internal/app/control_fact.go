package app

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// The owner validates this diagnostic DTO before it reaches the public error.
// Its safe metadata never reconstructs the owner's private error graph.
func supervisorUpgradeFactCause(fact infrastructure.UpgradeFailureFact, cause error) error {
	if fact == (infrastructure.UpgradeFailureFact{}) {
		return cause
	}
	return errors.Join(cause, &task.ControlFactError{ResourceKind: fact.ResourceKind, ResourceID: fact.ResourceID, FactKind: fact.FactKind, Name: fact.Name, ReasonCode: fact.ReasonCode, NextAction: fact.NextAction, Cause: task.ErrEvidenceFault})
}

// prunedTaskError returns the store's classification of a failure to reach
// task id. A task that retention retired is the public task_pruned fact, and
// an unreadable retirement record stays its evidence fault; every other error,
// including absence of a task that was never retired, is returned unchanged.
func prunedTaskError(ctx context.Context, store *taskdir.Store, id string, cause error) error {
	classified, _ := taskTargetFailure(ctx, store, id, cause)
	return classified
}

// taskTargetFailure reports the classified failure and whether it replaced
// cause, so callers never project a retirement-evidence fault as absence.
func taskTargetFailure(ctx context.Context, store *taskdir.Store, id string, cause error) (error, bool) {
	if fact, pruned := classifiedPrunedTaskFact(id, cause); pruned {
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
	if fact, pruned := classifiedPrunedTaskFact(id, classified); pruned {
		return fact, true
	}
	return classified, true
}

// prunedReadError projects an error already classified by a task-storage
// reader. Only a pure ErrTaskPruned qualifies; a joined fault stays a fault.
func prunedReadError(id string, err error) error {
	if fact, pruned := classifiedPrunedTaskFact(id, err); pruned {
		return fact
	}
	return err
}

func classifiedPrunedTaskFact(id string, classified error) (*task.ControlFactError, bool) {
	if !taskPrunedOnly(classified) {
		return nil, false
	}
	return &task.ControlFactError{ResourceKind: "task", ResourceID: id, FactKind: "task_record", Name: "tasks/" + id, ReasonCode: "task_pruned", NextAction: "none", Cause: classified}, true
}

// taskPrunedOnly admits only a retired-task error; a pruned marker joined to
// any other fault keeps that fault's classification.
func taskPrunedOnly(err error) bool {
	return task.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, task.ErrTaskPruned) })
}

func localTaskTargetError(ctx context.Context, store *taskdir.Store, id, command string, cause error) error {
	if classified, changed := taskTargetFailure(ctx, store, id, cause); changed {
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
			if command == "status" {
				return &task.ControlFactError{ResourceKind: "inspection", ResourceID: id, FactKind: "target_kind", Name: "inspection", ReasonCode: "inspection_not_task", NextAction: "inspect_inspection", Cause: cause}
			}
			return &task.ControlFactError{ResourceKind: "inspection", ResourceID: id, FactKind: "target_kind", Name: "inspection", ReasonCode: "inspection_requires_kind", NextAction: "settle_with_kind_inspection", Cause: cause}
		}
	}
	return &task.ControlFactError{ResourceKind: "task", ResourceID: id, FactKind: "task_record", Name: "tasks/" + id, ReasonCode: "task_not_found", NextAction: "check_task_id", Cause: cause}
}

func withSettlementBootstrap(ctx context.Context, store *taskdir.Store, action func(context.Context) error) error {
	entered := false
	err := pueue.WithExistingBootstrapLockContext(ctx, store.Root, func(locked context.Context) error { entered = true; return action(locked) })
	if !entered && task.RecordAbsent(err) {
		return &task.ControlFactError{ResourceKind: "root", ResourceID: store.RootID, FactKind: "evidence_record", Name: ".supervisor/bootstrap.lock", ReasonCode: "supervisor_not_initialized", NextAction: "inspect_supervisor", Cause: err}
	}
	return err
}
