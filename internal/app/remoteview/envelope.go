package remoteview

import (
	"bytes"
	"encoding/json"
	"errors"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/watch"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/interactionview"
)

// maxEnvelopeBytes leaves room in one frame for the fields around the envelope.
// It holds the largest interaction state with a full page of its events.
const maxEnvelopeBytes = remoteprotocol.MaxControlBytes - 128*1024

type Inspector struct{}

func (Inspector) Inspect(data json.RawMessage) (watch.Facts, error) {
	var response controlresponse.Envelope
	if err := json.Unmarshal(data, &response); err != nil {
		return watch.Facts{}, err
	}
	facts := watch.Facts{Error: response.Error != "", Outcome: response.Outcome != nil, TimedOut: response.Status == "timed_out", Interrupted: response.Status == "interrupted", Events: len(response.Events) > 0, Pending: response.Pending != nil}
	if response.Interaction != nil {
		facts.InteractionClosed = response.Interaction.Closed
		facts.InteractionPending = interactionview.InteractionWaiting(response.Interaction)
	}
	return facts, nil
}

func Encode(response remoteprotocol.Response, envelope controlresponse.Envelope, cause error) remoteprotocol.Response {
	envelope.Connector = envelope.Connector.WithWorkspace(false)
	var data bytes.Buffer
	err := responsejson.WriteResponse(&data, envelope.Command, &envelope, cause)
	if err != nil {
		code := "response_encoding"
		if errors.Is(err, commandoutput.ErrJSONResponseTooLarge) {
			code = "response_too_large"
		}
		response.Failure = remoteprotocol.FailureResponse(code, err)
		return response
	}
	// The wire escapes <, > and & again, so the bound applies to that form.
	wire, err := json.Marshal(json.RawMessage(data.Bytes()))
	if err != nil {
		response.Failure = remoteprotocol.FailureResponse("response_encoding", err)
		return response
	}
	if len(wire) > maxEnvelopeBytes {
		response.Failure = remoteprotocol.FailureResponse("response_too_large", commandoutput.ErrJSONResponseTooLarge)
		return response
	}
	response.Envelope = data.Bytes()
	return response
}
