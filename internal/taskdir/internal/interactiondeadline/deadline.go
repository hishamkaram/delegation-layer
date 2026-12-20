package interactiondeadline

import (
	"time"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/startedrecord"
)

func Open(req *taskspec.TaskRecord, state taskinteraction.InteractionState, started startedrecord.ProviderStartedRecord, now func() time.Time) error {
	when, err := time.Parse(time.RFC3339Nano, started.StartedAt)
	if err != nil {
		return err
	}
	budget, err := req.ExecutionBudget()
	if err != nil {
		return err
	}
	if budget.Unlimited() && state.Deadline == "" {
		return nil
	}
	deadline := when.Add(time.Duration(req.BudgetNanos - started.DiagnosticNanos))
	if state.Deadline != "" {
		deadline, err = time.Parse(time.RFC3339Nano, state.Deadline)
		if err != nil {
			return err
		}
	}
	if !now().Before(deadline) {
		return taskinteraction.ErrInteractionClosed
	}
	return nil
}
