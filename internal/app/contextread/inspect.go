package contextread

import (
	"context"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"

	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"

	"github.com/hishamkaram/delegation-layer/internal/app/assurance"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"

	"github.com/hishamkaram/delegation-layer/internal/pueue/restartview"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/connectorfacts"
)

func Inspect(ctx context.Context, a commandinput.Values, reader *taskdir.ReadOnlyStore, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	var observation connectorfacts.ConnectorContextObservation
	var err error
	if a.NativeAccess.DevicePath {
		observation, err = reader.InspectDevicePathConnectorContext(ctx, a.Cwd)
	} else if workspace := a.Connector.Workspace(); workspace != nil {
		observation, err = reader.InspectWorkspaceConnectorContext(ctx, workspace)
	} else {
		observation, err = reader.InspectConnectorContext(ctx, a.Cwd)
	}
	response.Connector = &connectorview.Response{ConnectorContextObservation: observation}
	if err != nil {
		return connectorfailure.Result(response, err)
	}
	if a.Connector.IncludeExecutionAssurance {
		response.Connector.ExecutionAssuranceFeature = assurance.Feature
	}
	if pending, readErr := restartview.Pending(ctx, reader.Root()); readErr != nil {
		return connectorfailure.Result(response, supervisorfailure.Public("private runtime readiness is unavailable", readErr))
	} else if pending {
		return connectorfailure.Result(response, restartstate.ErrPrivateRuntimeRestartPending)
	}
	if a.Connector.GatewayID != "" {
		registered := false
		response.Connector.OriginRegistered = &registered
		if slices.Contains(observation.Features, rootfeature.NamespaceAdmissionFeature) && slices.Contains(observation.Features, rootfeature.NamespaceMutationFeature) {
			state, readErr := reader.InspectOriginAdmissionContext(ctx, a.Connector.GatewayID, observation.RootToken)
			if readErr != nil {
				return connectorfailure.Result(response, readErr)
			}
			registered = state != nil
			response.Connector.OriginBarrier = connectorview.Barrier(state)
		}
	}
	return response, 0, nil
}
