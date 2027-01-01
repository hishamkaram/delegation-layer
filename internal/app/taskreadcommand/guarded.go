package taskreadcommand

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/connectorview"
	"github.com/hishamkaram/delegation-layer/internal/app/nativeview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	taskobserve "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

func (r Runtime) Guarded(ctx context.Context, a commandinput.Values, reader *taskdir.ReadOnlyStore, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	if response.Connector == nil || response.Connector.Receipt == nil {
		return nativeview.Failure(response, unresolved(response.Connector))
	}
	if a.Command == "status" {
		observed, err := taskobserve.ObserveCurrentTaskContext(ctx, reader, r.Queue(reader.Root()), r.Catalog, a.TaskID)
		if observed.Version != 0 {
			response.TaskObservation = &observed
			applyCurrent(&response, &observed)
		}
		if err != nil {
			return nativeview.Failure(response, err)
		}
		return response, 0, nil
	}
	request := taskread.Request{TaskID: a.TaskID, ExpectedRoot: a.Connector.ExpectedRoot}
	if a.Command == "events" {
		request.Operation, request.After = taskread.Events, a.After
	} else {
		request.Operation, request.Stream, request.Cursor = taskread.Logs, a.LogStream, a.LogCursor
		request.Offset, request.OffsetSet = a.LogOffset, a.LogOffsetSet
		if a.LogLimit < 0 || a.LogLimit > 65536 {
			return nativeview.Failure(response, taskread.Failure(taskread.InvalidRequest, "logs", errors.New("log range exceeds bound")))
		}
		request.Limit = int(a.LogLimit)
	}
	value, _, err := (taskread.Reader{Store: reader, Catalog: r.Catalog, Environment: r.Environment}).Read(ctx, request)
	if err != nil {
		return nativeview.Failure(response, err)
	}
	response.TaskRead = &value
	response.Interaction, response.Cursor = value.Interaction, value.EventCursor
	if value.Events != nil {
		response.Events = *value.Events
	}
	if value.Logs != nil {
		response.Raw = *value.Logs
	}
	return response, 0, nil
}

// unresolved says why a guarded command has no task to read.
func unresolved(connector *connectorview.Response) *taskread.Error {
	failure := taskread.Failure(taskread.TaskNotFound, "task", os.ErrNotExist)
	if connector == nil {
		return failure
	}
	switch connector.Resolution {
	case "unresolved":
		failure.Message = "This state root has an entry for the given task ID, but the task's records are not complete. Run the same command again later; if it repeats, report this failure."
	case "permanently_refused":
		failure.Message = "This state root permanently refuses the given task ID, so no task can have it. Check the task ID and --root."
	}
	return failure
}
