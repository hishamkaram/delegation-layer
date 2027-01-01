package interactionqueue

import (
	"bytes"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

func Replay(message taskinteraction.InteractionMessage, events []taskinteraction.InteractionEvent, state taskinteraction.InteractionState) (taskinteraction.InteractionDelivery, bool, error) {
	for _, event := range events {
		if event.Message == nil || event.Message.ID != message.ID {
			continue
		}
		message.TurnID = event.Message.TurnID
		a, aErr := controlrecord.MarshalCanonical(message)
		b, bErr := controlrecord.MarshalCanonical(event.Message)
		if err := errors.Join(aErr, bErr); err != nil {
			return taskinteraction.InteractionDelivery{}, true, err
		}
		if !bytes.Equal(a, b) {
			return taskinteraction.InteractionDelivery{}, true, &taskinteraction.MessageReusedError{MessageID: message.ID}
		}
		for _, delivery := range state.Deliveries {
			if delivery.MessageID == message.ID {
				return delivery, true, nil
			}
		}
		return taskinteraction.InteractionDelivery{}, true, task.ErrEvidenceFault
	}
	return taskinteraction.InteractionDelivery{}, false, nil
}

// Winner returns the ID of the reply that already answered the request this
// message replies to. A provider may ask again under a resolved request's ID,
// so only a reply after the latest such request counts.
func Winner(message taskinteraction.InteractionMessage, events []taskinteraction.InteractionEvent) string {
	if message.Kind != "reply" {
		return ""
	}
	winner := ""
	for _, event := range events {
		switch {
		case event.Request != nil && event.Request.ID == message.RequestID:
			winner = ""
		case event.Message != nil && event.Message.Kind == "reply" && event.Message.RequestID == message.RequestID:
			winner = event.Message.ID
		}
	}
	return winner
}

func nextQueuedInteraction(events []taskinteraction.InteractionEvent, state taskinteraction.InteractionState) *taskinteraction.InteractionMessage {
	queued := map[string]bool{}
	for _, delivery := range state.Deliveries {
		queued[delivery.MessageID] = delivery.State == "queued"
	}
	for _, event := range events {
		if event.Message != nil && queued[event.Message.ID] {
			copyMessage := *event.Message
			return &copyMessage
		}
	}
	return nil
}

// askedAgain reports that the provider reused the request ID after this reply
// was admitted. The reply answers the earlier question, never the later one.
func askedAgain(reply taskinteraction.InteractionMessage, events []taskinteraction.InteractionEvent) bool {
	admitted := false
	for _, event := range events {
		switch {
		case event.Message != nil && event.Message.ID == reply.ID:
			admitted = true
		case admitted && event.Request != nil && event.Request.ID == reply.RequestID:
			return true
		}
	}
	return false
}

func Prepare(message *taskinteraction.InteractionMessage, state taskinteraction.InteractionState) error {
	message.TurnID = state.TurnID
	return taskinteraction.ValidateInteractionMessage(*message, state)
}

func Next(events []taskinteraction.InteractionEvent, state taskinteraction.InteractionState) (*taskinteraction.InteractionMessage, taskinteraction.InteractionDelivery) {
	if state.Closed {
		return nil, taskinteraction.InteractionDelivery{}
	}
	next := nextQueuedInteraction(events, state)
	if next == nil {
		return nil, taskinteraction.InteractionDelivery{}
	}
	delivery := taskinteraction.InteractionDelivery{MessageID: next.ID, State: "unknown", Reason: "delivery attempted; native acknowledgement pending"}
	refusal := taskinteraction.ValidateInteractionMessage(*next, state)
	if refusal == nil && askedAgain(*next, events) {
		refusal = taskinteraction.ErrInteractionRequest
	}
	if refusal != nil {
		delivery.State, delivery.Reason = "rejected", refusal.Error()
	}
	return next, delivery
}
