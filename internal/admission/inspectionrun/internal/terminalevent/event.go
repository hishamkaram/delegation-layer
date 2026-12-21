package terminalevent

import (
	"context"
	"encoding/json"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionpoll"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/acceptance"
	"github.com/hishamkaram/delegation-layer/internal/admission/internal/observationproof"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func Accept(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, numericTaskID int64) (json.RawMessage, bool, bool, error) {
	if operation == nil || supervisor == nil || numericTaskID < 0 {
		return nil, false, false, task.ErrEvidenceFault
	}
	event, found, err := supervisor.ReadPrivateTerminalEvent(ctx, numericTaskID)
	if err != nil || !found {
		return nil, false, false, err
	}
	if event.NumericTaskID != numericTaskID {
		return nil, false, true, task.ErrEvidenceFault
	}
	// The callback is only a wake-up hint. Reconcile the exact immutable label
	// so a delayed callback cannot authorize a reused numeric ID and admission
	// never depends on a root-wide queue snapshot.
	job, current, reconcileErr := Current(ctx, operation, supervisor, numericTaskID)
	if reconcileErr != nil || !current {
		if facts, _, terminal, decisionErr := observationproof.AfterObservation(ctx, operation, reconcileErr); terminal || decisionErr != nil {
			return facts, terminal, true, decisionErr
		}
		return nil, false, true, reconcileErr
	}
	identity := operation.Request().SupervisorIdentity()
	identity.NumericTaskID = &numericTaskID
	observation := queueobservation.InspectionObservation{
		Binding:  supervisor.Binding(),
		Identity: identity,
		Job:      job,
		Matched:  true,
	}
	var facts json.RawMessage
	var terminal bool
	acceptErr := supervisor.CommitInspectionObservation(ctx, observation, func(observation queueobservation.InspectionObservation) error {
		var err error
		facts, terminal, err = acceptance.Completed(ctx, operation, supervisor, observation)
		return err
	})
	return facts, terminal, true, acceptErr
}

func Current(ctx context.Context, operation *inspectionop.Operation, supervisor *pueue.Client, numericTaskID int64) (queuestatus.Job, bool, error) {
	identity := operation.Request().SupervisorIdentity()
	identity.NumericTaskID = &numericTaskID
	observation, reconcileErr := supervisor.ReconcileInspection(ctx, identity)
	retry, classifiedErr := inspectionpoll.Classify(observation, reconcileErr)
	if retry || classifiedErr != nil {
		return queuestatus.Job{}, false, classifiedErr
	}
	if !observation.Matched || observation.Job.ID != numericTaskID || observation.Job.State != queueprotocol.StateEnded {
		return queuestatus.Job{}, false, nil
	}
	return observation.Job, true, nil
}
