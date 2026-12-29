package remotepassive

import (
	"context"
	"errors"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/app/activityview"
	"github.com/hishamkaram/delegation-layer/internal/app/remoteview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/taskview"

	"github.com/hishamkaram/delegation-layer/internal/config"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

func Observe(ctx context.Context, request remoteprotocol.Request, response remoteprotocol.Response, expected *taskdir.RootPin, open func(context.Context, string, *taskdir.RootPin) (*taskdir.ReadOnlyStore, error), report func(error)) remoteprotocol.Response {
	reader, err := open(ctx, request.Root, expected)
	if err != nil {
		response.Failure = remoteprotocol.FailureResponse("state_unavailable", err)
		return response
	}
	envelope, readErr := read(ctx, reader, request, response, report)
	readErr = errors.Join(readErr, reader.Close())
	if readErr != nil {
		response.Failure = remoteprotocol.FailureResponse("evidence_unavailable", readErr)
		return response
	}
	return remoteview.Encode(response, envelope, nil)
}

func read(ctx context.Context, reader *taskdir.ReadOnlyStore, request remoteprotocol.Request, response remoteprotocol.Response, report func(error)) (controlresponse.Envelope, error) {
	envelope := controlresponse.New(string(request.Operation))
	saved, err := reader.ReadTaskRequest(ctx, request.TaskID)
	if err != nil {
		return envelope, err
	}
	if request.IntentSHA256 == "" || saved.Remote == nil || saved.Remote.IntentSHA256 != request.IntentSHA256 {
		return envelope, remoteprotocol.ErrIdentity
	}
	evidence, err := reader.ReadTaskEvidence(ctx, request.TaskID)
	if err != nil {
		return envelope, err
	}
	if !evidence.Exists {
		return envelope, remoteprotocol.ErrAcceptanceUnknown
	}
	envelope.RootID, envelope.TaskID = response.Identity.RootID, request.TaskID
	taskview.FillInspection(&envelope, evidence.Inspection)
	envelope.Activity = activityview.Observe(ctx, reader, request.TaskID, report)
	switch {
	case request.Operation == remoteprotocol.Events:
		state, events, cursor, readErr := reader.ReadTaskInteraction(ctx, request.TaskID, request.After)
		if readErr != nil {
			return envelope, readErr
		}
		envelope.Interaction, envelope.Events, envelope.Cursor = &state, events, &cursor
	case saved.RequestedConfig.Interactive && (request.Operation == remoteprotocol.Status || request.Operation == remoteprotocol.Collect):
		err = endedInteraction(ctx, reader, evidence.Inspection, &envelope)
	}
	return envelope, err
}

// endedInteraction adds the interaction once saved records prove that it ended.
// This root is a copy, so an open journal says nothing about a live task. As in
// a local read, a damaged journal cannot hide a published outcome. Tasks of the
// previous release keep the output they had, which has no interaction here.
func endedInteraction(ctx context.Context, reader *taskdir.ReadOnlyStore, inspection *taskfacts.TaskInspection, envelope *controlresponse.Envelope) error {
	state, _, _, err := reader.ReadTaskInteraction(ctx, envelope.TaskID, 0)
	if err != nil {
		if inspection.Terminal() {
			return nil
		}
		return err
	}
	if state.Closed && state.Capabilities.AcceptsVersion2() {
		envelope.Interaction = &state
	}
	return nil
}

func Retired(ctx context.Context, pin taskdir.RootPin, request remoteprotocol.Request, response remoteprotocol.Response, cause error, open func(context.Context, string, *taskdir.RootPin) (*taskdir.ReadOnlyStore, error), report func(error)) remoteprotocol.Response {
	reader, err := open(ctx, request.Root, &pin)
	envelope := controlresponse.New("dispatch")
	envelope.RootID, envelope.TaskID, envelope.TaskRecord = response.Identity.RootID, request.TaskID, "created"
	if err == nil {
		var readErr error
		envelope, readErr = read(ctx, reader, request, response, report)
		err = errors.Join(readErr, reader.Close())
		envelope.Command = "dispatch"
		envelope.TaskRecord = "created"
	}
	if errors.Is(cause, config.ErrInvalidCwd) && prooferr.AllErrorCauses(cause, func(leaf error) bool { return errors.Is(leaf, config.ErrInvalidCwd) || errors.Is(leaf, os.ErrNotExist) }) {
		cause = nil
	}
	return remoteview.Encode(response, envelope, errors.Join(cause, err))
}
