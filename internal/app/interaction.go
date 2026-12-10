package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle"
)

func interactionCommand(a Arguments, deps storeDependencies) commandResult {
	return interactionCommandContext(context.Background(), a, deps)
}

func interactionCommandContext(ctx context.Context, a Arguments, deps storeDependencies) (result commandResult) {
	defer func() { result.connectorOutput = a.Connector.outputPolicy }()
	response := newResponse(a.Command)
	root, err := tasklifecycle.ResolveRoot(a.Root)
	if err != nil {
		return failed(response, err, 1)
	}
	store, err := openStoreContext(ctx, root, deps, false)
	if err != nil {
		return failed(response, err, 1)
	}
	defer func() { mergeCommandClose(&result, store.Close) }()
	td, err := store.OpenTask(a.TaskID)
	if err != nil {
		return failed(response, prunedTaskError(ctx, store, a.TaskID, err), 1)
	}
	defer func() { mergeCommandClose(&result, td.Close) }()
	guard, err := retainOpenedTaskGuardContext(ctx, a, store, td)
	if err != nil {
		return nativeReadFailure(response, err)
	}
	if guard != nil {
		defer func() {
			if guardErr := guard.Validate(ctx); guardErr != nil {
				clearNativeReadPayload(&result.response)
				mergeCommandClose(&result, func() error { return guardErr })
			}
		}()
	}
	response.RootID, response.TaskID = store.RootID, a.TaskID
	defer func() {
		// A task retired while its interaction was read is reported as pruned.
		if classified, changed := taskTargetFailure(ctx, store, a.TaskID, result.err); changed {
			result.err = classified
			result.response.setError(classified)
		}
	}()
	if a.Command == "events" {
		return observeInteractionContext(ctx, a, td, response)
	}
	message, err := interactionMessage(a)
	if err != nil {
		return failed(response, err, 2)
	}
	receipt, err := td.SubmitInteractionContext(ctx, message)
	if err != nil {
		return failed(response, err, 2)
	}
	response.Delivery = &receipt
	if err = fillInteraction(&response, td); err != nil {
		return failed(response, err, 1)
	}
	return commandResult{response: response}
}

func interactionMessage(a Arguments) (task.InteractionMessage, error) {
	message := task.InteractionMessage{ID: a.MessageID, Kind: a.Command, RequestID: a.RequestID}
	if a.Command == "steer" {
		data, err := tasklifecycle.ReadBriefInput(a.Brief, a.BriefBytes)
		message.Text = string(data)
		return message, err
	}
	if a.AnswersBytes != nil {
		if a.Answers != "" || len(a.AnswersBytes) > task.MaxControlRecordSize {
			return message, task.ErrControlRecordTooBig
		}
		return message, task.DecodeStrict(a.AnswersBytes, &message.Answers)
	}
	file, err := os.Open(a.Answers)
	if err != nil {
		return message, err
	}
	data, readErr := task.ReadBounded(file, task.MaxControlRecordSize)
	if err = errors.Join(readErr, file.Close()); err != nil {
		return message, err
	}
	err = task.DecodeStrict(data, &message.Answers)
	return message, err
}

func observeInteractionContext(ctx context.Context, a Arguments, td *taskdir.TaskDir, response Response) commandResult {
	deadline := time.Now().Add(a.Watch)
	for {
		if err := fillInteraction(&response, td); err != nil {
			return failed(response, err, 1)
		}
		if response.Interaction == nil {
			return failed(response, task.ErrInteractionUnavailable, 2)
		}
		events, cursor, err := td.InteractionEvents(a.After)
		if err != nil {
			return failed(response, err, 1)
		}
		response.Events, response.Cursor = events, &cursor
		if len(events) > 0 || response.Interaction.Closed {
			return commandResult{response: response}
		}
		if tasklifecycle.CollectionWatchExpired(a.Watch, deadline) || !waitForInteraction(ctx, deadline) {
			response.Pending = &PendingResponse{Kind: "interaction"}
			return commandResult{response: response, code: 3}
		}
	}
}

func writeHumanInteraction(output *strings.Builder, response Response) error {
	if response.Interaction != nil {
		writeHumanInteractionState(output, *response.Interaction)
	}
	if response.Delivery != nil {
		writeHumanDelivery(output, *response.Delivery)
	}
	for _, event := range response.Events {
		encoded, err := task.MarshalCanonical(event)
		if err != nil {
			return err
		}
		fmt.Fprintf(output, "event=%s\n", encoded)
	}
	if response.Cursor != nil {
		fmt.Fprintf(output, "cursor=%d\n", *response.Cursor)
	}
	return nil
}

func writeHumanInteractionState(output *strings.Builder, state task.InteractionState) {
	fmt.Fprintf(output, "interaction turn_id=%q closed=%t deadline=%q clarification=%t steering=%t cursor=%d\n", state.TurnID, state.Closed, state.Deadline, state.Capabilities.Clarification, state.Capabilities.Steering, state.Cursor)
	for _, request := range state.PendingRequests {
		fmt.Fprintf(output, "request=%q blocking=%t\n", request.ID, request.Blocking)
		for _, question := range request.Questions {
			fmt.Fprintf(output, "question=%q text=%q options=%q multiple=%t free_text=%t\n", question.ID, question.Text, question.Options, question.Multiple, question.FreeText)
		}
	}
	for _, delivery := range state.Deliveries {
		writeHumanDelivery(output, delivery)
	}
}

func writeHumanDelivery(output *strings.Builder, delivery task.InteractionDelivery) {
	fmt.Fprintf(output, "delivery message_id=%q state=%s reason=%q\n", delivery.MessageID, delivery.State, delivery.Reason)
}

func waitForInteraction(ctx context.Context, deadline time.Time) bool {
	remaining := time.Until(deadline)
	if remaining <= 0 {
		return false
	}
	timer := time.NewTimer(min(remaining, 100*time.Millisecond))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
