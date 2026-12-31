package interaction

import (
	"strings"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

const (
	steerRequestPrefix = "delegate-steer-"
	// steeringRejected stands in for a refusal without a readable reason.
	steeringRejected = "Codex rejected steering"
)

// encodeGuidance sends a message under its Delegate ID, which Codex returns
// once the message has entered the turn.
func (p *appServerProtocol) encodeGuidance(message taskinteraction.InteractionMessage) ([]byte, error) {
	if err := p.guidance.Send(message.ID); err != nil {
		return nil, err
	}
	return appServerFrame(steerRequestPrefix+message.ID, "turn/steer", map[string]any{
		"threadId": p.threadID, "expectedTurnId": p.turnID, "clientUserMessageId": message.ID, "input": appServerText(message.Text),
	})
}

// guidanceAnswered handles Codex's answer to a guidance request. Acceptance
// proves no delivery, so only a refusal is an event.
func (p *appServerProtocol) guidanceAnswered(messageID string, fields map[string]providerjson.Value) (exectransport.InteractionUpdate, error) {
	if failure, exists := fields["error"]; exists {
		null, err := streamfield.IsNull(failure)
		if err != nil {
			return exectransport.InteractionUpdate{}, err
		}
		if !null {
			if err = p.guidance.Refused(messageID); err != nil {
				return exectransport.InteractionUpdate{}, err
			}
			return deliveryUpdate(taskinteraction.InteractionDelivery{MessageID: messageID, State: "rejected", Reason: refusalReason(failure)}), nil
		}
	}
	result, ok := fields["result"]
	if !ok {
		return exectransport.InteractionUpdate{}, taskinteraction.ErrInteractionRequest
	}
	resultFields, err := result.Object("turnId")
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	turnID, err := streamfield.RequiredString(resultFields, "turnId", streamfield.MaxItemIDBytes)
	if err != nil || turnID != p.turnID {
		return exectransport.InteractionUpdate{}, taskfault.ErrIdentityMismatch
	}
	return exectransport.InteractionUpdate{}, p.guidance.Accepted(messageID)
}

// guidanceReturned handles a completed user message of the root turn. Only the
// first return of a message Delegate sent is proof, and it starts a new answer.
func (p *appServerProtocol) guidanceReturned(item providerjson.Value) (exectransport.InteractionUpdate, error) {
	fields, err := item.Object("clientId")
	if err != nil {
		return exectransport.InteractionUpdate{}, err
	}
	messageID, err := p.optionalText(fields, "clientId", streamfield.MaxItemIDBytes)
	if err != nil || messageID == "" {
		return exectransport.InteractionUpdate{}, err
	}
	returned, err := p.guidance.Returned(messageID)
	if err != nil || !returned {
		return exectransport.InteractionUpdate{}, err
	}
	p.answers.Guidance()
	return deliveryUpdate(taskinteraction.InteractionDelivery{MessageID: messageID, State: "acknowledged"}), nil
}

func deliveryUpdate(delivery taskinteraction.InteractionDelivery) exectransport.InteractionUpdate {
	return exectransport.InteractionUpdate{Events: []taskinteraction.InteractionEvent{{Kind: "delivery", Delivery: &delivery}}}
}

// refusalReason returns Codex's own words. The journal bounds their length.
func refusalReason(failure providerjson.Value) string {
	fields, err := failure.Object("message")
	if err != nil {
		return steeringRejected
	}
	message, err := streamfield.RequiredString(fields, "message", cxcontract.MaxInteractionQuestionText)
	if err != nil || strings.TrimSpace(message) == "" {
		return steeringRejected
	}
	return message
}
