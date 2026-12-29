package activity

import (
	"context"
	"errors"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/outputactivity"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/readiness"
)

// Reader reads existing task records only. It never asks a supervisor.
type Reader interface {
	ReportTaskEvidence(context.Context, string) (taskfacts.TaskEvidence, error)
	ReadNeverStartedTaskContext(context.Context, string) (bool, string, error)
	ReadLaunchedTaskRunnerReleased(context.Context, string) (bool, error)
	ReadTaskInteractionState(context.Context, string) (*taskinteraction.InteractionState, error)
	ReadTaskOutputActivity(context.Context, string) (*outputactivity.OutputActivity, error)
}

// Observation is one task's state beside the record facts it came from. Fault
// is a read that failed for the state only; Evidence and Passive stay valid.
type Observation struct {
	State    State
	Evidence taskfacts.TaskEvidence
	Passive  readiness.PassiveTaskObservation
	Fault    error
}

// Read derives the state of one existing task. On error the state is still
// set when the task exists, so a damaged record reads as Unknown. A missing
// task has no state.
func Read(ctx context.Context, reader Reader, id string) (Observation, error) {
	// A runner seals before it lets go. Reading the lease first means a released
	// lease with no seal afterwards is a lost runner, not one that just finished.
	gone, leaseErr := reader.ReadLaunchedTaskRunnerReleased(ctx, id)
	evidence, passive, err := readiness.ReadPassiveTaskObservation(ctx, reports{reader}, id)
	observed := Observation{Evidence: evidence, Passive: passive}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return observed, errors.Join(err, ctxErr)
	}
	if !evidence.Exists {
		return observed, err
	}
	facts := Facts{Evidence: evidence, Passive: passive, RunnerGone: gone, Unreadable: err != nil || leaseErr != nil}
	observed.Fault = leaseErr
	if !facts.Unreadable && evidence.Inspection.StartExists && evidence.Inspection.Outcome == nil {
		var interactionErr error
		facts.Interaction, interactionErr = reader.ReadTaskInteractionState(ctx, id)
		facts.Unreadable = interactionErr != nil
		observed.Fault = interactionErr
	}
	observed.State = Resolve(facts)
	if observed.State.Name == Unknown {
		output, outputErr := reader.ReadTaskOutputActivity(ctx, id)
		if output != nil {
			observed.State.LastOutputAt = output.LastProviderOutputAt
		}
		observed.Fault = errors.Join(observed.Fault, outputErr)
	}
	return observed, errors.Join(err, ctx.Err())
}

// reports answers readiness from evidence that is checked for a report.
type reports struct{ Reader }

func (r reports) ReadTaskEvidence(ctx context.Context, id string) (taskfacts.TaskEvidence, error) {
	return r.ReportTaskEvidence(ctx, id)
}
