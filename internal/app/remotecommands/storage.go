package remotecommands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/internal/peer"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	peercheck "github.com/hishamkaram/delegation-layer/internal/remote/capability"
	connretry "github.com/hishamkaram/delegation-layer/internal/remote/connection"
	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	remoteretirement "github.com/hishamkaram/delegation-layer/internal/remote/payload/retirement"
	remoteusage "github.com/hishamkaram/delegation-layer/internal/remote/payload/usage"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/targetabsence"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
)

type StorageInput struct {
	Action string
	TaskID string
	Scope  string
	Apply  bool
}

func (c Client) Storage(ctx context.Context, root string, input StorageInput) (report Report, resultErr error) {
	c = c.captureEnvironment()
	report.TaskID, report.Connectivity = input.TaskID, "not_connected"
	if input.Scope == "" {
		input.Scope = "both"
	}
	if err := input.validate(); err != nil {
		return report, err
	}
	id, err := remoteprotocol.ParseHandle(input.TaskID)
	if err != nil {
		return report, err
	}
	resolved, err := taskstatepath.ResolveRoot(root)
	if err != nil {
		return report, err
	}
	root = resolved
	reader, err := c.Stores.Read(ctx, root, nil)
	if err != nil {
		return report, err
	}
	defer func() { resultErr = errors.Join(targetabsence.RemoteTask(reader, id, resultErr), reader.Close()) }()
	if input.Action == "usage" {
		report.Usage = make(map[string]remoteusage.UsageReport)
	} else {
		report.Retirement = make(map[string]remoteretirement.RetirementReport)
	}
	if input.Scope != "destination" {
		resultErr = c.storageOrigin(ctx, reader, id, input, &report)
	}
	if input.Scope == "origin" {
		return report, resultErr
	}
	intent, err := readRemoteIntent(ctx, reader, id)
	if err != nil {
		return report, errors.Join(resultErr, err)
	}
	response, err := c.remoteStorageRequest(ctx, root, intent, input)
	report.Remote = &response
	if response.Identity.RootID != "" {
		report.Connectivity = "connected"
	}
	if len(response.Envelope) > 0 {
		err = errors.Join(err, report.readStorageResponse(input.Action, response.Envelope))
	}
	return report, errors.Join(resultErr, err)
}

func (c Client) remoteStorageRequest(ctx context.Context, root string, intent remoteprotocol.Intent, input StorageInput) (remoteprotocol.Response, error) {
	coordinator, err := peer.Recorded(root, intent, c.environment)
	if err != nil {
		return remoteprotocol.Response{}, err
	}
	if err = peercheck.Require(ctx, coordinator, intent.Destination, remoteprotocol.RetirementCapability); err != nil {
		return remoteprotocol.Response{}, err
	}
	digest, err := intentrecord.Digest(intent)
	if err != nil {
		return remoteprotocol.Response{}, err
	}
	operation := remoteprotocol.Usage
	if input.Action == "retire" {
		operation = remoteprotocol.Retire
	}
	return coordinator.Call(ctx, remoteprotocol.Request{Version: remoteprotocol.ProtocolVersion, Operation: operation, Root: intent.Destination.Root, Expected: &intent.Destination, TaskID: intent.TaskID, IntentSHA256: digest, Apply: input.Apply})
}

func (input StorageInput) validate() error {
	if (input.Action != "usage" && input.Action != "retire") || (input.Scope != "origin" && input.Scope != "destination" && input.Scope != "both") || (input.Action == "usage" && input.Apply) {
		return remoteprotocol.ErrProtocol
	}
	return nil
}

func (c Client) storageOrigin(ctx context.Context, reader *taskdir.ReadOnlyStore, id string, input StorageInput, report *Report) error {
	if input.Action == "usage" {
		local, err := remoteusage.Usage(ctx, reader, id, remotedata.Origin)
		report.Usage["origin"] = local
		return err
	}
	local, err := c.retireLocal(ctx, reader, id, input.Apply)
	report.Retirement["origin"] = local
	return err
}

func (report *Report) readStorageResponse(action string, data json.RawMessage) error {
	if action == "usage" {
		var value remoteusage.UsageReport
		if err := controlrecord.DecodeStrict(data, &value); err != nil {
			return err
		}
		report.Usage["destination"] = value
		return nil
	}
	var value remoteretirement.RetirementReport
	if err := controlrecord.DecodeStrict(data, &value); err != nil {
		return err
	}
	report.Retirement["destination"] = value
	return nil
}

func (c Client) retireLocal(ctx context.Context, reader *taskdir.ReadOnlyStore, id string, apply bool) (value remoteretirement.RetirementReport, resultErr error) {
	if !apply {
		return remoteretirement.PreviewRetirement(ctx, reader, id, remotedata.Origin)
	}
	store, err := c.Stores.Open(ctx, reader.Root(), false, nil)
	if err != nil {
		return value, err
	}
	defer func() {
		if !taskdir.CleanupRetainsStore(resultErr, store) {
			resultErr = errors.Join(resultErr, store.Close())
		}
	}()
	return remoteretirement.Retire(ctx, store, id, remotedata.Origin, true)
}

func (c Client) storageRemote(ctx context.Context, request remoteprotocol.Request, response remoteprotocol.Response) (result remoteprotocol.Response) {
	reader, err := c.Stores.Read(ctx, request.Root, c.pin)
	if err != nil {
		return storageFailure(response, err)
	}
	var operationErr error
	defer func() {
		if closeErr := reader.Close(); closeErr != nil {
			result = storageFailure(result, errors.Join(operationErr, closeErr))
		}
	}()
	if request.Operation == remoteprotocol.Usage {
		value, readErr := remoteusage.Usage(ctx, reader, request.TaskID, remotedata.Destination)
		operationErr = readErr
		return storageEnvelope(response, value, readErr)
	}
	if !request.Apply {
		value, readErr := remoteretirement.PreviewRetirement(ctx, reader, request.TaskID, remotedata.Destination)
		operationErr = readErr
		return storageEnvelope(response, value, readErr)
	}
	store, err := c.Stores.Open(ctx, request.Root, false, c.pin)
	if err != nil {
		operationErr = err
		return storageFailure(response, err)
	}
	value, err := remoteretirement.Retire(ctx, store, request.TaskID, remotedata.Destination, true)
	if !taskdir.CleanupRetainsStore(err, store) {
		err = errors.Join(err, store.Close())
	}
	operationErr = err
	return storageEnvelope(response, value, err)
}

func storageEnvelope(response remoteprotocol.Response, value any, cause error) remoteprotocol.Response {
	data, err := json.Marshal(value)
	if err == nil && len(data) <= remoteprotocol.MaxControlBytes/2 {
		response.Envelope = data
	} else {
		cause = errors.Join(cause, err, fmt.Errorf("remote storage report exceeds limit"))
	}
	if cause != nil {
		return storageFailure(response, cause)
	}
	return response
}

func storageFailure(response remoteprotocol.Response, cause error) remoteprotocol.Response {
	code := "storage_failed"
	if prooferr.AllErrorCauses(cause, func(err error) bool { return connretry.Transient(err) || errors.Is(err, task.ErrLockBusy) }) {
		code = "storage_busy"
	}
	response.Failure = remoteprotocol.FailureResponse(code, cause)
	return response
}
