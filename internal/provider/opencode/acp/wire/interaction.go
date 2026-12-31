package wire

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/provider/acp/elicitation"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

const (
	// MethodSteering is OpenCode's extension that gives a running prompt a new
	// message.
	MethodSteering = "_session/steering"
	// MethodCancelRequest withdraws a request its sender no longer waits for.
	MethodCancelRequest = "$/cancel_request"
	// GuidanceHeader is a visible text block before the exact message, for the
	// reason BriefHeader gives.
	GuidanceHeader = "Guidance for the delegated task. The next text block is the exact message from the requester."

	steeringIDPrefix = "delegate-steer-"
	promptRequired   = "promptRequired"
)

type acpSteeringFrame struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      string         `json:"id"`
	Method  string         `json:"method"`
	Params  steeringParams `json:"params"`
}

type steeringParams struct {
	SessionID string         `json:"sessionId"`
	Prompt    []acpTextBlock `json:"prompt"`
}

// EncodeSteering returns the request that gives text to the running prompt. Its
// ID is a string, so it never meets the integer IDs of the other requests.
func EncodeSteering(messageID, session, text string) ([]byte, error) {
	return encodeACPFrame(acpSteeringFrame{
		JSONRPC: "2.0", ID: steeringIDPrefix + messageID, Method: MethodSteering,
		Params: steeringParams{SessionID: session, Prompt: []acpTextBlock{{Type: "text", Text: GuidanceHeader}, {Type: "text", Text: text}}},
	})
}

// SteeringMessageID returns the message a response answers. steering is false
// when the response has an integer ID and answers another request.
func SteeringMessageID(value providerjson.Value) (messageID string, steering bool, err error) {
	raw, err := value.Raw(maxACPRequestID)
	if err != nil {
		return "", false, fmt.Errorf("%w: response id: %w", ErrProtocol, err)
	}
	if len(raw) == 0 || raw[0] != '"' {
		return "", false, nil
	}
	id, err := value.String(maxACPRequestID)
	if err != nil {
		return "", true, fmt.Errorf("%w: response id: %w", ErrProtocol, err)
	}
	messageID, found := strings.CutPrefix(id, steeringIDPrefix)
	if !found || recordid.ValidateTaskID(messageID) != nil {
		return "", true, fmt.Errorf("%w: response id is not an adapter request id", ErrProtocol)
	}
	return messageID, true, nil
}

// SteeringSupported reports whether an initialize result offers steering. The
// offer is an optional extension, so an unusable one is no offer.
func SteeringSupported(result map[string]providerjson.Value) bool {
	meta, err := RequiredObject(result, "_meta", "steering")
	if err != nil {
		return false
	}
	steering, err := RequiredObject(meta, "steering", "supported")
	if err != nil {
		return false
	}
	raw, err := steering["supported"].Raw(len("true"))
	return err == nil && string(raw) == "true"
}

// SteeringRefused reports whether OpenCode did not take a guidance message. Any
// other outcome may have reached the model.
func SteeringRefused(response Message) bool {
	if response.Failed {
		return true
	}
	fields, err := response.Result.Object("outcome")
	if err != nil {
		return false
	}
	outcome, err := RequiredString(fields, "outcome", MaxControlBytes)
	return err == nil && outcome == promptRequired
}

// CancelledRequest returns the native ID that a MethodCancelRequest names.
func CancelledRequest(params providerjson.Value) (json.RawMessage, error) {
	fields, err := params.Object("requestId")
	if err != nil {
		return nil, fmt.Errorf("%w: cancel params: %w", ErrProtocol, err)
	}
	id, ok := fields["requestId"]
	if !ok {
		return nil, fmt.Errorf("%w: cancel params name no request", ErrProtocol)
	}
	return RequestID(id)
}

// EncodeQuestionReply returns the response to a question.
func EncodeQuestionReply(id json.RawMessage, reply elicitation.Reply) ([]byte, error) {
	return encodeACPFrame(acpResultFrame[elicitation.Reply]{JSONRPC: "2.0", ID: id, Result: reply})
}

// EncodeQuestionMode refuses a question in a mode that was not advertised.
func EncodeQuestionMode(id json.RawMessage) ([]byte, error) {
	return encodeError(id, elicitation.InvalidParams, "only form questions are supported by the Delegate OpenCode ACP client")
}

// EncodeQuestionCancelled answers a question OpenCode withdrew.
func EncodeQuestionCancelled(id json.RawMessage) ([]byte, error) {
	return encodeError(id, elicitation.RequestCancelled, "request cancelled")
}

func encodeError(id json.RawMessage, code int, message string) ([]byte, error) {
	return encodeACPFrame(acpErrorFrame{JSONRPC: "2.0", ID: id, Error: acpRPCError{Code: code, Message: message}})
}
