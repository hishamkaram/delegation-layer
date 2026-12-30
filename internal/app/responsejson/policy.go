package responsejson

import (
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson/gatewayinteraction"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

type Policy struct {
	Limit     int
	Connector connectorview.Policy
}

func SelectPolicy(arguments commandinput.Values, response controlresponse.Envelope, policy connectorview.Policy) Policy {
	limit := OrdinaryLimit(response)
	if arguments.Connector.HasGuards() || response.Connector != nil || response.TaskRead != nil || response.NativeRead != nil {
		limit = 4 * controlrecord.MaxControlRecordSize
	}
	return Policy{Limit: limit, Connector: policy}
}

func OrdinaryLimit(response controlresponse.Envelope) int {
	if response.Command == "schedule" && response.Schedule != nil && response.Schedule.Request != nil {
		return 2 * controlrecord.MaxControlRecordSize
	}
	return commandoutput.MaxJSONResponseBytes
}

// ProjectConnectorOutput selects what one caller receives. Installed Gateways
// reject unknown fields, so InteractionMode, ContinuedBy, Activity, Alerts, the winner of
// a reply conflict and newer interaction fields reach local callers only; a
// Gateway reads the mode from its receipt. Binding calls also keep only the
// control consumer's fields. Every changed nested value is copied; canonical
// evidence stays read-only.
func ProjectConnectorOutput(response controlresponse.Envelope, policy connectorview.Policy) controlresponse.Envelope {
	if policy == connectorview.Local {
		return response
	}
	response.InteractionMode, response.ContinuedBy, response.Activity, response.Alerts = "", nil, nil, nil
	response.Interaction, response.Events = gatewayinteraction.State(response.Interaction), gatewayinteraction.Events(response.Events)
	response.TaskObservation, response.TaskRead = gatewayinteraction.Observation(response.TaskObservation), gatewayinteraction.Read(response.TaskRead)
	response.Failure = response.Failure.WithoutWinner()
	if policy == connectorview.Legacy {
		return response
	}
	projection := controlresponse.Envelope{
		SchemaVersion: response.SchemaVersion, Command: response.Command, RootID: response.RootID, TaskID: response.TaskID,
		TaskRecord: response.TaskRecord, Status: response.Status, Admission: response.Admission, Liveness: response.Liveness, Publication: response.Publication,
		Connector: response.Connector, ExecutionAssurance: response.ExecutionAssurance, Outcome: response.Outcome, Payload: response.Payload,
		ResultRange: response.ResultRange, Stop: response.Stop, Failure: response.Failure, Error: response.Error, ErrorTruncated: response.ErrorTruncated,
		TaskObservation: response.TaskObservation, TaskRead: response.TaskRead, NativeRead: response.NativeRead,
		Interaction: response.Interaction, Delivery: response.Delivery, Events: response.Events, Cursor: response.Cursor,
	}
	if response.Command == "logs" && response.TaskRead != nil && response.TaskRead.Operation == taskread.Logs {
		projection.Raw = response.Raw
	}
	projection.Connector = response.Connector.BindingCopy()
	if response.Failure != nil {
		failure := *response.Failure
		failure.RecoveryCommand = ""
		projection.Failure = &failure
	}
	return projection
}
