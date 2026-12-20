package observation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionpoll"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionproof"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionrun/internal/terminalevent"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/journalfault"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/observationproof"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

func Await(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, submission inspectionqueue.Submission, reportStageCleanup func(error)) (facts json.RawMessage, resultErr error) {
	defer func() {
		facts, resultErr = finalizeInspectionAwait(ctx, operation, facts, resultErr, reportStageCleanup)
	}()
	state, err := newInspectionAwaitStateWithRetry(ctx, operation, supervisor, submission)
	if err != nil {
		return nil, err
	}
	state.reportStageCleanup = reportStageCleanup
	return observeInspectionUntilTerminal(ctx, operation, supervisor, &state)
}

func finalizeInspectionAwait(ctx context.Context, operation *inspectionop.Operation, facts json.RawMessage, resultErr error, reportStageCleanup func(error)) (json.RawMessage, error) {
	resultErr = normalizeInspectionAwaitError(ctx, operation, resultErr)
	if resultErr == nil {
		return facts, nil
	}
	// Durable inspection proof is the admission authority. An observer can
	// fail after the guardian has already published valid result, lifetime,
	// and Wait evidence. Preserve failed journal reads through that decision.
	recordedFacts, _, terminal, recordedErr := observationproof.AfterObservation(ctx, operation, resultErr)
	if terminal || recordedErr != nil {
		inspectionqueue.ReportReplacedStageCleanup(reportStageCleanup, resultErr, recordedErr)
		return recordedFacts, recordedErr
	}
	return facts, resultErr
}

func newInspectionAwaitStateWithRetry(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, submission inspectionqueue.Submission) (inspectionAwaitState, error) {
	for {
		state, err := newInspectionAwaitState(ctx, operation, supervisor, submission)
		if err == nil {
			return state, nil
		}
		if !retryInspectionJournalContention(ctx, operation, err) {
			return inspectionAwaitState{}, err
		}
		if err = waitInspectionObservation(ctx); err != nil {
			return inspectionAwaitState{}, err
		}
	}
}

func observeInspectionUntilTerminal(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, state *inspectionAwaitState) (json.RawMessage, error) {
	for {
		facts, ended, observeErr := state.observe(ctx, operation, supervisor)
		if ended || observeErr != nil {
			if retryInspectionJournalContention(ctx, operation, observeErr) {
				if err := waitInspectionObservation(ctx); err != nil {
					return nil, err
				}
				continue
			}
			return facts, observeErr
		}
		if err := waitInspectionObservation(ctx); err != nil {
			return nil, err
		}
	}
}

func retryInspectionJournalContention(ctx context.Context, operation *inspectionop.Operation, err error) bool {
	return prooferr.DecisionIs(err, task.ErrLockBusy) && journalfault.WaitOnly(err) && operation != nil &&
		!inspectionqueue.DeadlineReached(ctx, operation)
}

func (state *inspectionAwaitState) observe(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client) (json.RawMessage, bool, error) {
	if inspectionqueue.DeadlineReached(ctx, operation) {
		if facts, _, terminal, err := observationproof.AfterObservation(ctx, operation, nil); terminal || err != nil {
			return facts, true, err
		}
		return nil, true, state.polls.Expired()
	}
	if facts, recorded, terminal, err := inspectionproof.RecordedInspectionFacts(ctx, operation); terminal || err != nil {
		return facts, true, err
	} else if recorded {
		return nil, false, nil
	}
	completed, err := inspectionCompletionHint(ctx, operation)
	if err != nil {
		return nil, true, err
	}
	facts, ended, handled, err := state.observeTerminalEvent(ctx, operation, supervisor, completed)
	if state.polls.RememberRetry(err) {
		return nil, false, nil
	}
	if ended || err != nil || handled {
		return facts, ended, err
	}
	now := time.Now()
	if !state.polls.Due(now, completed) {
		return nil, false, nil
	}
	facts, ended, err = pollInspectionStatus(ctx, operation, supervisor, &state.identity, state.reportStageCleanup)
	if state.polls.RememberRetry(err) {
		return nil, false, nil
	}
	return facts, ended, err
}

func newInspectionAwaitState(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, submission inspectionqueue.Submission) (inspectionAwaitState, error) {
	identity, err := inspectionqueue.InspectionIdentityContext(ctx, operation)
	if err != nil {
		return inspectionAwaitState{}, err
	}
	state := inspectionAwaitState{identity: identity}
	if supervisor == nil || identity.NumericTaskID == nil {
		return state, nil
	}
	enabled, err := supervisor.PrivateTerminalEventsEnabled(ctx)
	if enabled {
		state.polls = inspectionpoll.WithTerminalEvents(submission.TerminalEventRegistrationKnown, submission.TerminalEventRegistered)
	}
	return state, err
}

func (state *inspectionAwaitState) observeTerminalEvent(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, completed bool) (json.RawMessage, bool, bool, error) {
	if !state.polls.AwaitingEvent() || state.identity.NumericTaskID == nil {
		return nil, false, false, nil
	}
	facts, observed, handled, err := terminalevent.Accept(ctx, operation, supervisor, *state.identity.NumericTaskID)
	if inspectionpoll.RetryCause(err) != nil {
		return nil, false, false, err
	}
	if handled {
		state.polls.EventHandled(time.Now(), completed)
	}
	if observed || err != nil {
		return facts, true, false, err
	}
	return nil, false, handled, nil
}

func normalizeInspectionAwaitError(ctx context.Context, operation *inspectionop.Operation, err error) error {
	if err == nil || prooferr.DecisionIs(err, inspectioncontract.ErrAdmissionExpired) || !prooferr.DecisionIs(err, context.DeadlineExceeded) || journalfault.ReadFault(err) {
		return err
	}
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) && !operation.Expired(time.Now()) {
		return err
	}
	return prooferr.Classify(inspectioncontract.ErrAdmissionExpired, err)
}

func waitInspectionObservation(ctx context.Context) error {
	timer := time.NewTimer(inspectionpoll.Interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return inspectioncontract.ErrAdmissionExpired
	case <-timer.C:
		return nil
	}
}
