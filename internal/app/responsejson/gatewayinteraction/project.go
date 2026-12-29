// Package gatewayinteraction removes the interaction fields that installed
// Gateways do not declare. A Gateway rejects a whole reply that has one. It can
// show the labels of a question whose options have values, but not answer it.
package gatewayinteraction

import (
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

func projectRequests(requests []taskinteraction.InteractionRequest) []taskinteraction.InteractionRequest {
	projection := slices.Clone(requests)
	for index := range projection {
		projection[index] = projectRequest(projection[index])
	}
	return projection
}

func projectRequest(request taskinteraction.InteractionRequest) taskinteraction.InteractionRequest {
	request.Questions = slices.Clone(request.Questions)
	for index := range request.Questions {
		question := &request.Questions[index]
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
		message.Author = ""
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
