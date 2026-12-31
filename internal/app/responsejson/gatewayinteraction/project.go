// Package gatewayinteraction owns what installed Gateways see of an interaction
// and what they may answer. A Gateway rejects a whole reply that has a field it
// does not declare, so newer fields are removed.
package gatewayinteraction

import (
	"fmt"
	"slices"

	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentview"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

// State returns a copy; canonical evidence stays read-only.
func State(state *taskinteraction.InteractionState) *taskinteraction.InteractionState {
	if state == nil {
		return nil
	}
	projection := *state
	projection.Capabilities.Version = 0
	projection.UnansweredRequests = nil
	projection.PendingRequests = projectRequests(state.PendingRequests)
	return &projection
}

// CheckReply refuses an answer to a question that was shown without its values.
// One option's label can be another's value, so the label a Gateway sends back
// could silently choose the wrong option.
func CheckReply(message taskinteraction.InteractionMessage, state taskinteraction.InteractionState) error {
	if message.Kind != "reply" {
		return nil
	}
	for _, request := range state.PendingRequests {
		if request.ID != message.RequestID {
			continue
		}
		for _, question := range request.Questions {
			if len(question.Choices) != 0 {
				return fmt.Errorf("%w: question %s: %w", taskinteraction.ErrInteractionRequest, question.ID, choice.ErrValuesNotShown)
			}
		}
	}
	return nil
}

func projectRequests(requests []taskinteraction.InteractionRequest) []taskinteraction.InteractionRequest {
	projection := slices.Clone(requests)
	for index := range projection {
		projection[index] = projectRequest(projection[index])
	}
	return projection
}

func projectRequest(request taskinteraction.InteractionRequest) taskinteraction.InteractionRequest {
	request.Dismissible = false
	request.Questions = slices.Clone(request.Questions)
	for index := range request.Questions {
		question := &request.Questions[index]
		question.Optional, question.MinChoices, question.MaxChoices = false, 0, 0
		if len(question.Choices) != 0 {
			question.Options, question.Choices = choice.Labels(question.Choices), nil
		}
	}
	return request
}

func Events(events []taskinteraction.InteractionEvent) []taskinteraction.InteractionEvent {
	if events == nil {
		return nil
	}
	projection := make([]taskinteraction.InteractionEvent, len(events))
	for index, event := range events {
		projection[index] = projectEvent(event)
	}
	return projection
}

func projectEvent(event taskinteraction.InteractionEvent) taskinteraction.InteractionEvent {
	event.StdoutBytes = nil
	if event.Capabilities != nil {
		capabilities := *event.Capabilities
		capabilities.Version = 0
		event.Capabilities = &capabilities
	}
	if event.Request != nil {
		request := projectRequest(*event.Request)
		event.Request = &request
	}
	if event.Message != nil {
		message := *event.Message
		message.Author, message.Action = "", ""
		event.Message = &message
	}
	return event
}

func Observation(observation *currentview.CurrentTaskObservation) *currentview.CurrentTaskObservation {
	if observation == nil {
		return nil
	}
	projection := *observation
	projection.Interaction = State(observation.Interaction)
	return &projection
}

func Read(read *taskread.Response) *taskread.Response {
	if read == nil {
		return nil
	}
	projection := *read
	projection.Interaction = State(read.Interaction)
	if read.Events != nil {
		events := Events(*read.Events)
		projection.Events = &events
	}
	return &projection
}
