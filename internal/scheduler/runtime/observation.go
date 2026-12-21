package runtime

import (
	"context"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/recording"

	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func (l *loop) finish(ctx context.Context, result taskResult) error {
	if result.dispatch {
		delete(l.live, result.occurrence.TaskID)
		l.admissions--
	} else {
		l.reconciling = ""
	}
	phase := "observe"
	if result.dispatch {
		phase = "dispatch"
	}
	if err := l.reportTaskError(result); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if result.state.Observation.ObservedAt.IsZero() {
		if result.err != nil && result.state.Release == nil {
			return nil
		}
		return fmt.Errorf("%w: missing task observation %s", task.ErrInvariantFault, result.occurrence.TaskID)
	}
	if err := scheduleoccurrence.ValidateObservation(result.state.Observation); err != nil {
		return runfailure.StoreError("invalid observation", result.occurrence, prooferr.Classify(task.ErrInvariantFault, err))
	}
	writer := recording.Writer{Store: l.config.Store, Clock: l.config.Clock, Evidence: l.config.Evidence, Report: l.event}
	if err := writer.Observation(ctx, result.occurrence, result.state.Observation); err != nil {
		return err
	}
	if result.state.Observation.FaultCode != "" {
		l.event(result.occurrence, phase, result.state.Observation.FaultCode)
	}
	if result.state.Release != nil {
		occurrence := result.occurrence
		if result.state.Attempt != nil {
			occurrence.Attempt = result.state.Attempt
		}
		return writer.Release(ctx, occurrence, *result.state.Release)
	}
	l.event(result.occurrence, phase, "observed")
	return nil
}

func (l *loop) reportTaskError(result taskResult) error {
	if result.state.Attempt != nil && l.config.Report != nil {
		f := result.state.Attempt
		l.config.Report(Event{ScheduleID: result.occurrence.ScheduleID, TaskID: result.occurrence.TaskID, Phase: "admission", Code: f.Code, Stage: f.Stage, NextAction: f.NextAction})
	}
	if result.err == nil {
		return nil
	}
	phase := "observe"
	if result.dispatch {
		phase = "dispatch"
	}
	l.event(result.occurrence, phase, "task_error")
	if errors.Is(result.err, runfailure.ErrRootIdentity) || errors.Is(result.err, runfailure.ErrTaskCleanupUnresolved) || errors.Is(result.err, runfailure.ErrAttemptPersistence) {
		return runfailure.StoreError(phase, result.occurrence, result.err)
	}
	return nil
}
