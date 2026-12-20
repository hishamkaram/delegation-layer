package observation

import (
	"context"
	"encoding/json"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionpoll"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/acceptance"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/journalfault"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/observationproof"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func inspectionCompletionHint(ctx context.Context, operation *inspectionop.Operation) (bool, error) {
	_, _, err := operation.ReadCompletedContext(ctx)
	if task.RecordAbsent(err) {
		return false, nil
	}
	return err == nil, journalfault.MarkRead(err)
}

func pollInspectionStatus(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, identity *queueprotocol.InspectionIdentity, reportStageCleanup func(error)) (json.RawMessage, bool, error) {
	var acceptedFacts json.RawMessage
	var acceptedEnded bool
	observation, observeErr := inspectionqueue.Reconcile(ctx, operation, supervisor, *identity, func(observation queueobservation.InspectionObservation) error {
		var acceptErr error
		acceptedFacts, acceptedEnded, acceptErr = acceptance.Completed(ctx, operation, supervisor, observation)
		return acceptErr
	}, reportStageCleanup)
	if facts, _, terminal, decisionErr := observationproof.AfterObservation(ctx, operation, observationproof.WithPending(observeErr, observation.Pending)); terminal || decisionErr != nil {
		inspectionqueue.ReportReplacedStageCleanup(reportStageCleanup, observeErr, decisionErr)
		return facts, terminal, decisionErr
	}
	if acceptedEnded {
		return acceptedFacts, acceptedEnded, observeErr
	}
	retry, classifiedErr := inspectionpoll.Classify(observation, observeErr)
	if retry {
		return nil, false, classifiedErr
	}
	if classifiedErr != nil {
		return nil, true, classifiedErr
	}
	if observation.Matched && observation.Job.State == queueprotocol.StateEnded {
		// The observation was already committed under the verified lease when
		// its local evidence was ready. If that evidence was not ready yet,
		// the next watchdog owns the next acceptance attempt.
		return nil, false, nil
	}
	return nil, false, nil
}
