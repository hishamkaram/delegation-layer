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
			return taskinteraction.InteractionDelivery{}, true, taskinteraction.ErrInteractionConflict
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

func interactionReplyExists(message taskinteraction.InteractionMessage, events []taskinteraction.InteractionEvent) bool {
	if message.Kind != "reply" {
		return false
	}
	for _, event := range events {
		if event.Message != nil && event.Message.Kind == "reply" && event.Message.RequestID == message.RequestID {
			return true
		}
	}
	return false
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

func Prepare(message *taskinteraction.InteractionMessage, events []taskinteraction.InteractionEvent, state taskinteraction.InteractionState) error {
	message.TurnID = state.TurnID
	if err := taskinteraction.ValidateInteractionMessage(*message, state); err != nil {
		return err
	}
	if interactionReplyExists(*message, events) {
		return taskinteraction.ErrInteractionConflict
	}
	return nil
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
	if validationErr := taskinteraction.ValidateInteractionMessage(*next, state); validationErr != nil {
		delivery.State = "rejected"
		delivery.Reason = validationErr.Error()
	}
	return next, delivery
}
