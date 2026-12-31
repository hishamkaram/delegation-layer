package runnerstop

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	execexpiry "github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// causeTerminator is a lifetime that records why it ended the task.
type causeTerminator interface {
	TerminateForCause(context.Context, string) error
}

var errCauseUnsupported = errors.New("lifetime does not support this stop cause")

type Stopper struct {
	client   *pueue.Client
	taskDir  *taskdir.TaskDir
	lifetime execution.Lifetime
}

func New(client *pueue.Client, dir *taskdir.TaskDir, lifetime execution.Lifetime) *Stopper {
	return &Stopper{client: client, taskDir: dir, lifetime: lifetime}
}

func (s *Stopper) PrepareBudget(deadline time.Time) (execexpiry.BudgetRequest, error) {
	return s.PrepareStop(deadline, "budget")
}

func (s *Stopper) PrepareStop(deadline time.Time, cause string) (execexpiry.BudgetRequest, error) {
	if cause == lifetimerecord.LifetimeTerminationRecovery {
		return s.prepareRecovery()
	}
	permit, request, err := s.prepareStopForCause(deadline, cause)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context) error {
		requestCtx := execution.DetachBudgetRequestContext(ctx)
		if s.lifetime != nil {
			return s.stopLifetime(requestCtx, permit, request)
		}
		result, stopErr := s.client.Stop(requestCtx, permit)
		releaseErr := permit.Release()
		return errors.Join(stopErr, releaseErr, s.recordStopResult(requestCtx, request, result))
	}, nil
}

// prepareRecovery ends a provider that cannot finish starting. No limit that the
// user set has expired, so no stop request is saved: the guardian's termination
// record alone says what happened.
func (s *Stopper) prepareRecovery() (execexpiry.BudgetRequest, error) {
	lifetime, ok := s.lifetime.(causeTerminator)
	if !ok {
		return nil, errCauseUnsupported
	}
	return func(ctx context.Context) error {
		return lifetime.TerminateForCause(execution.DetachBudgetRequestContext(ctx), lifetimerecord.LifetimeTerminationRecovery)
	}, nil
}

func (s *Stopper) stopLifetime(ctx context.Context, permit *taskdir.StopPermit, request *stoprecord.StopRequestRecord) error {
	if permit == nil || request == nil || request.NumericTaskID == nil {
		return errors.Join(task.ErrInvalidPermit, permit.Release())
	}
	if err := permit.Consume(); err != nil {
		return errors.Join(err, permit.Release())
	}
	var terminateErr error
	if request.Cause == silencepolicy.StopCauseOutputSilence {
		if lifetime, ok := s.lifetime.(causeTerminator); ok {
			terminateErr = lifetime.TerminateForCause(ctx, request.Cause)
		} else {
			terminateErr = errCauseUnsupported
		}
	} else {
		terminateErr = s.lifetime.Terminate(ctx)
	}
	var recordErr error
	if terminateErr == nil {
		facts := stoprecord.StopReplyFacts{NumericTaskID: *request.NumericTaskID, Action: "terminate", Acknowledged: true}
		recordErr = errors.Join(recordErr, s.taskDir.RecordStopReplyContext(ctx, request.RequestID, facts))
	}
	return errors.Join(terminateErr, recordErr, permit.Release())
}

func (s *Stopper) prepareStopForCause(deadline time.Time, cause string) (*taskdir.StopPermit, *stoprecord.StopRequestRecord, error) {
	if !silencepolicy.IsDeadlineStopCause(cause) {
		return nil, nil, taskfault.ErrInvalidEnum
	}
	permit, err := s.taskDir.PrepareStop(cause, cause, deadline)
	if err != nil {
		return nil, nil, err
	}
	request, err := permit.Request()
	if err != nil {
		return permit, nil, errors.Join(err, permit.Release())
	}
	return permit, request, nil
}

func (s *Stopper) recordStopResult(ctx context.Context, request *stoprecord.StopRequestRecord, result pueue.StopResult) error {
	if request == nil {
		return nil
	}
	var recordErr error
	if result.Acknowledged != nil && result.NumericTaskID != nil {
		recordErr = errors.Join(recordErr, s.taskDir.RecordStopReplyContext(ctx, request.RequestID, stoprecord.StopReplyFacts{NumericTaskID: *result.NumericTaskID, Action: result.Action, Acknowledged: *result.Acknowledged, Message: result.Message}))
	}
	if result.ObservedState == queueprotocol.StateEnded && result.NumericTaskID != nil {
		recordErr = errors.Join(recordErr, s.taskDir.RecordStopObservationContext(ctx, request.RequestID, stoprecord.StopObservationFacts{NumericTaskID: *result.NumericTaskID, State: "ended", Terminated: true}))
	}
	return recordErr
}
