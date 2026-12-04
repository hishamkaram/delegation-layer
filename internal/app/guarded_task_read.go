package app

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

func connectorObservedTaskContext(ctx context.Context, a Arguments, deps Dependencies, reader *taskdir.ReadOnlyStore, response Response) commandResult {
	if response.Connector == nil || response.Connector.Receipt == nil {
		return nativeReadFailure(response, taskread.Failure(taskread.TaskNotFound, "task", os.ErrNotExist))
	}
	if a.Command == "status" {
		observed, err := tasklifecycle.ObserveCurrentTaskContext(ctx, reader, currentTaskQueue(reader.Root(), deps), deps.Catalog, a.TaskID)
		if observed.Version != 0 {
			response.TaskObservation = &observed
			applyCurrentTaskResponse(&response, &observed)
		}
		if err != nil {
			return nativeReadFailure(response, err)
		}
		return commandResult{response: response}
	}
	request := taskread.Request{TaskID: a.TaskID, ExpectedRoot: a.Connector.ExpectedRoot}
	if a.Command == "events" {
		request.Operation, request.After = taskread.Events, a.After
	} else {
		request.Operation, request.Stream, request.Cursor = taskread.Logs, a.LogStream, a.LogCursor
		request.Offset, request.OffsetSet = a.LogOffset, a.LogOffsetSet
		if a.LogLimit < 0 || a.LogLimit > 65536 {
			return nativeReadFailure(response, taskread.Failure(taskread.InvalidRequest, "logs", errors.New("log range exceeds bound")))
		}
		request.Limit = int(a.LogLimit)
	}
	value, _, err := (taskread.Reader{Store: reader, Catalog: deps.Catalog, Environment: deps.Environment}).Read(ctx, request)
	if err != nil {
		return nativeReadFailure(response, err)
	}
	response.TaskRead = &value
	response.Interaction, response.Cursor = value.Interaction, value.EventCursor
	if value.Events != nil {
		response.Events = *value.Events
	}
	if value.Logs != nil {
		response.Raw = *value.Logs
	}
	return commandResult{response: response}
}

// Authority/cleanup failures cannot release bytes from a successful earlier
// read. Ordinary refresh errors may retain independently validated task facts.
func clearNativeReadPayload(response *Response) {
	response.TaskRead, response.TaskObservation, response.NativeRead = nil, nil, nil
	response.Interaction, response.Delivery, response.Cursor = nil, nil, nil
	response.Events, response.Raw, response.Outcome, response.Payload = nil, nil, nil, nil
	response.EvidenceSHA256, response.Status = "", ""
	response.Admission, response.Liveness, response.Publication = task.AdmissionUnknown.String(), task.LivenessUndetermined.String(), task.PublicationUnknown.String()
}

// The negotiated task family exposes fixed typed failures even when origin
// loading or root selection fails before an inner read/mutation is entered.
func classifyGuardedTaskFailure(a Arguments, result *commandResult) {
	if a.Connector.ExpectedRoot == "" || result.err == nil {
		return
	}
	switch a.Command {
	case "events", "logs", "reply", "steer":
	case "status":
		if !a.Connector.ObserveOnly {
			return
		}
	default:
		return
	}
	policy := result.connectorOutput
	*result = nativeReadFailure(result.response, result.err)
	result.connectorOutput = policy
}
