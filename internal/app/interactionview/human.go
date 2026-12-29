package interactionview

import (
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
)

func WriteHuman(output *strings.Builder, state *taskinteraction.InteractionState, delivery *taskinteraction.InteractionDelivery, events []taskinteraction.InteractionEvent, cursor *uint64) error {
	if state != nil {
		writeHumanInteractionState(output, *state)
	}
	if delivery != nil {
		writeHumanDelivery(output, *delivery)
	}
	for _, event := range events {
		encoded, err := controlrecord.MarshalCanonical(event)
		if err != nil {
			return err
		}
		fmt.Fprintf(output, "event=%s\n", encoded)
		if event.Message != nil {
			fmt.Fprintf(output, "message_id=%q author=%q\n", event.Message.ID, author.Display(event.Message.Author))
		}
	}
	if cursor != nil {
		fmt.Fprintf(output, "cursor=%d\n", *cursor)
	}
	return nil
}

func writeHumanInteractionState(output *strings.Builder, state taskinteraction.InteractionState) {
	fmt.Fprintf(output, "interaction turn_id=%q closed=%t deadline=%q clarification=%t steering=%t cursor=%d\n", state.TurnID, state.Closed, state.Deadline, state.Capabilities.Clarification, state.Capabilities.Steering, state.Cursor)
	writeHumanRequests(output, "request", state.PendingRequests)
	writeHumanRequests(output, "unanswered_request", state.UnansweredRequests)
	for _, delivery := range state.Deliveries {
		writeHumanDelivery(output, delivery)
	}
}

func writeHumanRequests(output *strings.Builder, name string, requests []taskinteraction.InteractionRequest) {
	for _, request := range requests {
		fmt.Fprintf(output, "%s=%q blocking=%t\n", name, request.ID, request.Blocking)
		for _, question := range request.Questions {
			fmt.Fprintf(output, "question=%q text=%q options=%q multiple=%t free_text=%t\n", question.ID, question.Text, question.Options, question.Multiple, question.FreeText)
			for _, option := range question.Choices {
				fmt.Fprintf(output, "choice label=%q value=%q\n", option.Label, option.Value)
			}
		}
	}
}

func writeHumanDelivery(output *strings.Builder, delivery taskinteraction.InteractionDelivery) {
	fmt.Fprintf(output, "delivery message_id=%q state=%s reason=%q\n", delivery.MessageID, delivery.State, delivery.Reason)
}
