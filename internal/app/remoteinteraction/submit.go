package remoteinteraction

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/interactionview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Submit sends one message to a task. encode turns the result into the answer.
func Submit(ctx context.Context, request remoteprotocol.Request, response remoteprotocol.Response, open func(context.Context, string, bool) (*taskdir.Store, error), encode func(remoteprotocol.Response, controlresponse.Envelope, error) remoteprotocol.Response) remoteprotocol.Response {
	if request.Control == nil || request.Control.Message == nil {
		response.Failure = remoteprotocol.FailureResponse("invalid_control", remoteprotocol.ErrProtocol)
		return response
	}
	store, err := open(ctx, request.Root, false)
	if err != nil {
		response.Failure = remoteprotocol.FailureResponse("state_unavailable", err)
		return response
	}
	td, err := store.OpenTask(request.TaskID)
	if err != nil {
		response.Failure = remoteprotocol.FailureResponse("task_unavailable", errors.Join(err, store.Close()))
		return response
	}
	receipt, err := td.SubmitInteractionContext(ctx, *request.Control.Message, nil)
	envelope := controlresponse.New(string(request.Operation))
	envelope.RootID, envelope.TaskID = store.RootID, request.TaskID
	err = errors.Join(err, td.Close(), store.Close())
	interactionview.FillSubmission(&envelope, receipt, err)
	if err != nil {
		envelope.SetError(err)
	}
	return encode(response, envelope, err)
}
