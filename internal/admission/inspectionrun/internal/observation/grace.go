package observation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionlifetime"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionpoll"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionproof"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/acceptance"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/journalfault"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/observationproof"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	supervisorstaged "github.com/hishamkaram/delegation-layer/internal/supervisor/staged"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// awaitCompletedInspectionObservation gives the observer one independent,
// bounded control-plane window after the admission clock has elapsed. It never
// extends provider work: both eligible completion and the guardian's
// empty-scope termination must already prove they happened before the
// immutable admission deadline.
func AfterDeadline(parent context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, awaitErr error) (json.RawMessage, error) {
	if !prooferr.DecisionIs(awaitErr, inspectioncontract.ErrAdmissionExpired) || journalfault.ReadFault(awaitErr) || operation == nil || supervisor == nil {
		return nil, awaitErr
	}
	// This existing independent proof window must retain the caller's resource
	// values without reviving its expired observation or the provider deadline.
	proofParent := context.WithoutCancel(parent)
	proofCtx, cancelProof := context.WithTimeout(proofParent, pueue.PrivateStatusObservationTimeout)
	facts, _, terminal, proofErr := inspectionproof.RecordedInspectionFacts(proofCtx, operation)
	cancelProof()
	if terminal || proofErr != nil {
		return facts, observationproof.RetainPending(proofErr, awaitErr)
	}
	observationDeadline := operation.Deadline().Add(pueue.PrivateStatusObservationTimeout)
	if !time.Now().Before(observationDeadline) {
		return nil, awaitErr
	}
	ctx, cancel := context.WithDeadline(proofParent, observationDeadline)
	defer cancel()
	facts, err := observeCompletedInspection(ctx, operation, supervisor, supervisorstaged.PendingInspectionCommand(awaitErr))
	if err == nil {
		return facts, nil
	}
	if journalfault.ReadFault(err) {
		return nil, observationproof.RetainPending(err, awaitErr)
	}
	if supervisorstaged.PendingInspectionCommand(err) != nil {
		return nil, prooferr.Classify(awaitErr, err)
	}
	if prooferr.DecisionIs(err, inspectioncontract.ErrAdmissionExpired) ||
		(prooferr.DecisionIs(err, context.DeadlineExceeded) && journalfault.WaitOnly(err)) {
		return nil, awaitErr
	}
	return nil, err
}

func completedInspectionCommit(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, accepted *completedInspectionAcceptance) pueue.InspectionObservationCommit {
	return func(observation queueobservation.InspectionObservation) error {
		facts, ended, err := acceptance.Completed(ctx, operation, supervisor, observation)
		accepted.facts = facts
		accepted.ended = ended
		return err
	}
}

func awaitPendingCompletedInspection(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, pending *pueue.Pending) (completedInspectionObservationResult, error) {
	if err := ctx.Err(); err != nil {
		return completedInspectionObservationResult{}, errors.Join(err, &pueue.InFlightError{Pending: pending})
	}
	identity, err := inspectionqueue.InspectionIdentityContext(ctx, operation)
	if err != nil {
		return completedInspectionObservationResult{}, observationproof.WithPending(err, pending)
	}
	accepted := completedInspectionAcceptance{}
	observation, observeErr := supervisor.AwaitInspectionObservationWithLease(ctx, identity, pending, completedInspectionCommit(ctx, operation, supervisor, &accepted))
	if facts, _, terminal, decisionErr := observationproof.AfterObservation(ctx, operation, observationproof.WithPending(observeErr, observation.Pending)); terminal || decisionErr != nil {
		return completedInspectionObservationResult{facts: facts, acceptedEnded: terminal}, decisionErr
	}
	if accepted.ended {
		return completedInspectionObservationResult{facts: accepted.facts, acceptedEnded: true}, observeErr
	}
	if current := supervisorstaged.PendingInspectionCommand(observeErr); current != nil {
		return completedInspectionObservationResult{pending: current}, nil
	}
	retry, classifiedErr := inspectionpoll.Classify(observation, observeErr)
	if retry || classifiedErr != nil {
		return completedInspectionObservationResult{}, classifiedErr
	}
	if observation.Matched && observation.Job.State == queueprotocol.StateEnded {
		return completedInspectionObservationResult{completed: &observation}, nil
	}
	return completedInspectionObservationResult{}, nil
}

func (state *completedInspectionObservationState) consumePending(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client) (completedInspectionObservationStep, error) {
	observed, err := awaitPendingCompletedInspection(ctx, operation, supervisor, state.pending)
	state.pending = observed.pending
	if observed.acceptedEnded {
		return completedInspectionObservationStep{facts: observed.facts, done: true}, err
	}
	if err != nil {
		return completedInspectionObservationStep{}, err
	}
	if observed.completed != nil {
		state.completed = observed.completed
	}
	return completedInspectionObservationStep{}, nil
}

func reconcileCompletedInspection(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client) (completedInspectionObservationResult, error) {
	identity, err := inspectionqueue.InspectionIdentityContext(ctx, operation)
	if err != nil {
		return completedInspectionObservationResult{}, err
	}
	accepted := completedInspectionAcceptance{}
	observation, observeErr := supervisor.ReconcileInspectionWithLease(ctx, identity, completedInspectionCommit(ctx, operation, supervisor, &accepted))
	if facts, _, terminal, decisionErr := observationproof.AfterObservation(ctx, operation, observationproof.WithPending(observeErr, observation.Pending)); terminal || decisionErr != nil {
		return completedInspectionObservationResult{facts: facts, acceptedEnded: terminal}, decisionErr
	}
	if accepted.ended {
		return completedInspectionObservationResult{facts: accepted.facts, acceptedEnded: true}, observeErr
	}
	current := supervisorstaged.PendingInspectionCommand(observeErr)
	if current == nil {
		current = observation.Pending
	}
	if current != nil {
		return completedInspectionObservationResult{pending: current}, nil
	}
	retry, classifiedErr := inspectionpoll.Classify(observation, observeErr)
	if retry || classifiedErr != nil {
		return completedInspectionObservationResult{}, classifiedErr
	}
	if !observation.Matched || observation.Job.State != queueprotocol.StateEnded {
		return completedInspectionObservationResult{wait: true}, nil
	}
	return completedInspectionObservationResult{completed: &observation}, nil
}

func commitCompletedInspection(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, observation queueobservation.InspectionObservation) (completedInspectionObservationResult, error) {
	accepted := completedInspectionAcceptance{}
	commitErr := supervisor.CommitInspectionObservation(ctx, observation, completedInspectionCommit(ctx, operation, supervisor, &accepted))
	if facts, _, terminal, decisionErr := observationproof.AfterObservation(ctx, operation, commitErr); terminal || decisionErr != nil {
		return completedInspectionObservationResult{facts: facts, acceptedEnded: terminal}, decisionErr
	}
	if accepted.ended || commitErr != nil {
		return completedInspectionObservationResult{facts: accepted.facts, acceptedEnded: accepted.ended}, commitErr
	}
	return completedInspectionObservationResult{}, nil
}

func (state *completedInspectionObservationState) observeReady(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client) (completedInspectionObservationStep, error) {
	ready, err := inspectionlifetime.TimelyCompletion(ctx, operation)
	if err != nil {
		return completedInspectionObservationStep{}, err
	}
	if !ready {
		return completedInspectionObservationStep{wait: true}, nil
	}
	if state.completed != nil {
		committed, commitErr := commitCompletedInspection(ctx, operation, supervisor, *state.completed)
		if committed.acceptedEnded || commitErr != nil {
			return completedInspectionObservationStep{facts: committed.facts, done: true}, commitErr
		}
		return completedInspectionObservationStep{wait: true}, nil
	}
	return state.reconcileAndCommit(ctx, operation, supervisor)
}

func (state *completedInspectionObservationState) reconcileAndCommit(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client) (completedInspectionObservationStep, error) {
	observed, err := reconcileCompletedInspection(ctx, operation, supervisor)
	if observed.acceptedEnded {
		return completedInspectionObservationStep{facts: observed.facts, done: true}, err
	}
	if err != nil {
		return completedInspectionObservationStep{}, err
	}
	if observed.pending != nil {
		state.pending = observed.pending
		return completedInspectionObservationStep{}, nil
	}
	if observed.wait {
		return completedInspectionObservationStep{wait: true}, nil
	}
	committed, commitErr := commitCompletedInspection(ctx, operation, supervisor, *observed.completed)
	if committed.acceptedEnded || commitErr != nil {
		return completedInspectionObservationStep{facts: committed.facts, done: true}, commitErr
	}
	return completedInspectionObservationStep{}, nil
}

func (state *completedInspectionObservationState) observe(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client) (completedInspectionObservationStep, error) {
	if state.pending != nil {
		step, err := state.consumePending(ctx, operation, supervisor)
		if step.done || err != nil {
			return step, err
		}
		if state.pending != nil {
			return completedInspectionObservationStep{}, nil
		}
	}
	if facts, _, terminal, err := inspectionproof.RecordedInspectionFacts(ctx, operation); terminal || err != nil {
		return completedInspectionObservationStep{facts: facts, done: terminal}, err
	}
	return state.observeReady(ctx, operation, supervisor)
}

func observeCompletedInspection(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, pending *pueue.Pending) (json.RawMessage, error) {
	state := completedInspectionObservationState{pending: pending}
	for {
		step, err := state.observe(ctx, operation, supervisor)
		if retryErr := inspectionpoll.RetryCause(err); retryErr != nil {
			if err = waitInspectionObservation(ctx); err != nil {
				return nil, errors.Join(err, retryErr)
			}
			continue
		}
		if step.done || err != nil {
			return step.facts, err
		}
		if !step.wait {
			continue
		}
		if err = waitInspectionObservation(ctx); err != nil {
			return nil, err
		}
	}
}
