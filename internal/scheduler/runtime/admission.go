package runtime

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/internal/claiming"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/tick"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func (l *loop) admit(ctx context.Context, summary contract.ScheduleSummary, due time.Time) error {
	claims := claiming.Authority{Store: l.config.Store, Clock: l.config.Clock, NewTaskID: l.config.NewTaskID, Report: l.event}
	candidate, ready, err := claims.Prepare(ctx, summary, due)
	if err != nil || !ready {
		return err
	}
	claim := candidate.Claim
	if l.live[claim.TaskID] || l.reconciling == claim.TaskID {
		return fmt.Errorf("%w: scheduler reused live task %s", task.ErrInvariantFault, claim.TaskID)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Recheck after definition/ID preparation, immediately before the short
	// claim transaction. Clock rollback also cannot authorize an early claim.
	now := l.config.Clock.Now().UTC()
	if !tick.WithinClaimWindow(now, due) {
		return nil
	}
	l.live[claim.TaskID] = true
	l.admissions++
	authorized, err := claims.Arm(ctx, claim)
	if err != nil || !authorized {
		delete(l.live, claim.TaskID)
		l.admissions--
		return err
	}
	delete(l.held, claim.ScheduleID)
	l.selectionAfter = claim.ScheduleID
	occurrence := scheduleoccurrence.ClaimedOccurrence(claim)
	request := DispatchRequest{TaskID: claim.TaskID, Definition: candidate.Definition}
	l.event(occurrence, "claim", "armed")
	l.workers.Go(func() {
		state, dispatchErr := l.config.Tasks.Dispatch(request)
		if state.Attempt != nil {
			if store, ok := l.config.Store.(contract.ReliabilityStore); ok {
				saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
				saveErr := store.RecordAttempt(saveCtx, request.TaskID, *state.Attempt)
				cancel()
				if saveErr != nil {
					dispatchErr = errors.Join(dispatchErr, runfailure.ErrAttemptPersistence, saveErr)
				}
			}
		}
		l.results <- taskResult{occurrence: occurrence, state: state, err: dispatchErr, dispatch: true}
	})
	return nil
}
