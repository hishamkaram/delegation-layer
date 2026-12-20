package startbinding

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/startrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/recordfault"
)

func Validate(start *startrecord.ProviderStartRecord, req *taskspec.TaskRecord, root, id, specHash, metaHash string) error {
	if err := startrecord.ValidateProviderStartRecord(start); err != nil {
		return recordfault.Content(err)
	}
	requestedBudget, budgetErr := req.ExecutionBudget()
	startBudget, startErr := start.ExecutionBudget()
	if budgetErr != nil || startErr != nil {
		return recordfault.Content(errors.Join(budgetErr, startErr))
	}
	if requestedBudget != startBudget {
		return taskfault.ErrIdentityMismatch
	}
	if start.RootID != root || start.TaskID != id || start.SpecSHA256 != specHash || start.MetaSHA256 != metaHash || start.BudgetNanos != req.BudgetNanos {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

// RequestedBudget binds an omitted start budget to the immutable request.
func RequestedBudget(req *taskspec.TaskRecord, budget int64) (int64, error) {
	if budget == 0 {
		budget = req.BudgetNanos
	}
	if budget != req.BudgetNanos {
		return 0, task.ErrRequestConflict
	}
	return budget, nil
}
