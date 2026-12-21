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
)

type Inspector struct{}

func (Inspector) Inspect(data json.RawMessage) (watch.Facts, error) {
	var response controlresponse.Envelope
	if err := json.Unmarshal(data, &response); err != nil {
		return watch.Facts{}, err
	}
	facts := watch.Facts{Error: response.Error != "", Outcome: response.Outcome != nil, TimedOut: response.Status == "timed_out", Interrupted: response.Status == "interrupted", Events: len(response.Events) > 0, Pending: response.Pending != nil}
	if response.Interaction != nil {
		facts.InteractionClosed = response.Interaction.Closed
		facts.InteractionPending = len(response.Interaction.PendingRequests) > 0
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
	if data.Len() > remoteprotocol.MaxControlBytes/2 {
		response.Failure = remoteprotocol.FailureResponse("response_too_large", commandoutput.ErrJSONResponseTooLarge)
		return response
	}
	response.Envelope = data.Bytes()
	return response
}
