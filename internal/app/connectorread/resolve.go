package connectorread

import (
	"context"
	"reflect"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorrequest"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/readiness"

	"github.com/hishamkaram/delegation-layer/internal/app/assurance"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskorigin "github.com/hishamkaram/delegation-layer/internal/task/origin"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Resolve(ctx context.Context, a commandinput.Values, origin *taskorigin.GatewayOrigin, reader *taskdir.ReadOnlyStore, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	refusal, err := reader.ReadDurableNamespaceRefusalContext(ctx, a.TaskID)
	if err != nil {
		return response, 0, err
	}
	if refusal != nil {
		if refusal.Origin != nil && !reflect.DeepEqual(refusal.Origin, origin) {
			return response, 0, task.ErrRequestConflict
		}
		response.Connector.Resolution = "permanently_refused"
		return response, 0, nil
	}
	exists, err := reader.ConnectorTaskEntryExistsContext(ctx, a.TaskID)
	if err != nil {
		return response, 0, err
	}
	if !exists {
		response.Connector.Resolution = "absent"
		return response, 0, nil
	}
	response.Connector.Resolution = "unresolved"
	receipt, err := reader.ReadConnectorReceiptContext(ctx, a.TaskID)
	if task.RecordAbsent(err) {
		return response, 3, nil
	}
	if err != nil {
		return response, 0, err
	}
	if err = connectorrequest.Match(a, origin, *receipt); err != nil {
		return response, 0, err
	}
	response.Connector.Receipt = receipt
	response.Connector.Resolution = "existing"
	facts, observation, err := readiness.ReadPassiveTaskObservation(ctx, reader, a.TaskID)
	if task.RecordAbsent(err) {
		response.Connector.Resolution = "unresolved"
		return response, 3, nil
	}
	if err != nil {
		return response, 0, err
	}
	response.Admission, response.Liveness, response.Publication = observation.Admission.String(), observation.Liveness.String(), observation.Publication.String()
	if facts.Inspection != nil {
		response.Outcome = facts.Inspection.Outcome
	}
	response.ExecutionAssurance, err = assurance.Optional(a.Connector.IncludeExecutionAssurance, facts.Lifetime)
	if err != nil {
		return response, 0, err
	}
	closure, closureErr := reader.ReadConnectorExecutionClosureContext(ctx, a.TaskID)
	if closureErr != nil {
		return response, 0, closureErr
	}
	response.Connector.ExecutionClosure = closure.Proof
	response.Connector.ExecutionClosurePending = closure.PendingReason
	return response, 0, nil
}
