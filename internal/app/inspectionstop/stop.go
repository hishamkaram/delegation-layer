package inspectionstop

import (
	"context"
	"errors"
	"time"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	execexpiry "github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	inspectionstage "github.com/hishamkaram/delegation-layer/internal/inspection/operation/stage"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// A journal failure while stopping can retain the worker's own operation
// lock. Distinguish it at the source from a failed external stop, even when
// they have the same native cause. An already claimed stop and a published
// record with only an orphaned stage still allow expiry settlement.
type inspectionStopJournalError struct{ error }

func (e *inspectionStopJournalError) Unwrap() error { return e.error }

func inspectionStopJournalOutcome(err error) error {
	if err == nil || inspectionstage.OnlyStageCleanup(err) || prooferr.AllErrorCauses(err, func(cause error) bool {
		return prooferr.DecisionIs(cause, inspectioncontract.ErrStopAlreadyClaimed)
	}) {
		return err
	}
	return &inspectionStopJournalError{err}
}

// Stopper prepares one durable stop intent at expiry. The
// preparation path performs no supervisor call; the returned request owns the
// external observation and is deliberately never released by the worker.
type Stopper struct {
	operation *inspectionop.Operation
	client    *pueue.Client
	identity  queueprotocol.InspectionIdentity
	lifetime  execution.Lifetime
}

func New(operation *inspectionop.Operation, client *pueue.Client, identity queueprotocol.InspectionIdentity, lifetime execution.Lifetime) *Stopper {
	return &Stopper{operation: operation, client: client, identity: identity, lifetime: lifetime}
}

func JournalFailed(err error) bool {
	var journal *inspectionStopJournalError
	return errors.As(err, &journal)
}

func (s *Stopper) PrepareBudget(deadline time.Time) (execexpiry.BudgetRequest, error) {
	if s == nil || s.operation == nil || s.client == nil {
		return nil, task.ErrInvalidPermit
	}
	permit, _, err := s.operation.ClaimStop(deadline)
	if err != nil {
		return nil, inspectionStopJournalOutcome(err)
	}
	return func(ctx context.Context) error {
		requestCtx := execution.DetachBudgetRequestContext(ctx)
		if s.lifetime != nil {
			return s.stopLifetime(requestCtx, permit)
		}
		result, stopErr := s.client.StopInspection(requestCtx, permit, s.identity)
		recordErr := Record(requestCtx, s.operation, result)
		return errors.Join(stopErr, inspectionStopJournalOutcome(recordErr))
	}, nil
}

func (s *Stopper) stopLifetime(ctx context.Context, permit *inspectionop.StopPermit) error {
	if permit == nil {
		return task.ErrInvalidPermit
	}
	if err := permit.Consume(); err != nil {
		return err
	}
	if err := s.lifetime.Terminate(ctx); err != nil {
		return err
	}
	numericTaskID := permit.InspectionStopNumericTaskID()
	if numericTaskID == nil {
		return task.ErrEvidenceFault
	}
	// The guardian acknowledgment proves the native lifetime is empty. The
	// existing inspection observer remains the sole owner of the separate
	// Pueue-ended observation after this worker exits.
	return inspectionStopJournalOutcome(s.operation.RecordStopReplyContext(ctx, *numericTaskID, "terminate", true))
}

// Record keeps acknowledgment and termination as separate
// durable facts. Only an explicit command acknowledgment is written as a
// reply; an observation is written only for a fresh ended-state observation.
func Record(ctx context.Context, operation *inspectionop.Operation, result pueue.StopResult) error {
	if ctx == nil || operation == nil {
		return task.ErrEvidenceFault
	}
	var resultErr error
	if result.Acknowledged != nil {
		if result.NumericTaskID == nil {
			return task.ErrEvidenceFault
		}
		resultErr = errors.Join(resultErr, operation.RecordStopReplyContext(ctx, *result.NumericTaskID, result.Action, *result.Acknowledged))
	}
	if result.ObservedState == queueprotocol.StateEnded {
		if result.NumericTaskID == nil {
			return prooferr.Classify(task.ErrEvidenceFault, resultErr)
		}
		resultErr = errors.Join(resultErr, operation.RecordStopObservationContext(ctx, *result.NumericTaskID))
	}
	return resultErr
}
