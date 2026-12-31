package remotecommands

import (
	"context"
	"errors"
	"io"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/framing"
	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/retiredadmission"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/remotecontrol"
	"github.com/hishamkaram/delegation-layer/internal/remote"
	peercheck "github.com/hishamkaram/delegation-layer/internal/remote/capability"
	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	remoteinputsbinding "github.com/hishamkaram/delegation-layer/internal/remote/payload/inputs/binding"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	remotewire "github.com/hishamkaram/delegation-layer/internal/remote/wire"
	"github.com/hishamkaram/delegation-layer/internal/task/connectorfeature"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
)

func (c Client) Serve(input io.Reader, output io.Writer) int {
	remotecontrol.PrepareRemoteControlProcess()
	ctx, cancel := context.WithTimeout(context.Background(), remote.DefaultTransferTimeout)
	defer cancel()
	reader, err := framing.NewInput(ctx, input, remote.DefaultTransferIdleTimeout)
	if err != nil {
		return 2
	}
	writer, err := framing.NewOutput(ctx, output, remote.DefaultTransferIdleTimeout)
	if err != nil {
		return 2
	}
	frame := remotewire.Framer{Reader: reader, Writer: writer}
	request, err := frame.ReadRequest()
	if err != nil {
		return 2
	}
	response := c.Execute(ctx, request)
	if err = frame.WriteResponse(response); err != nil {
		return 1
	}
	return 0
}

func (c Client) Execute(ctx context.Context, request remoteprotocol.Request) (response remoteprotocol.Response) {
	response.Version = remoteprotocol.ProtocolVersion
	if request.Operation == remoteprotocol.Admit {
		response.TaskRecord = "not_created"
	}
	if request.Operation == remoteprotocol.Reconcile {
		response.TaskRecord = "unknown"
	}
	if err := request.Validate(); err != nil {
		response.Failure = remoteprotocol.FailureResponse("invalid_request", err)
		return response
	}
	root, err := taskstatepath.ResolveRoot(request.Root)
	if err != nil {
		response.Failure = remoteprotocol.FailureResponse("root_unavailable", err)
		return response
	}
	response.Identity.Root = root
	if request.Expected != nil && request.Root != request.Expected.Root {
		response.Failure = remoteprotocol.FailureResponse("identity_mismatch", remoteprotocol.ErrIdentity)
		return response
	}
	if err = c.prepareRemoteRoot(ctx, request.Operation, root); err != nil {
		response.Failure = remoteprotocol.FailureResponse("root_unavailable", err)
		return response
	}
	reader, err := c.Stores.Read(ctx, root, c.pin)
	if err != nil {
		response.Failure = remoteprotocol.FailureResponse("root_unavailable", err)
		return response
	}
	defer func() {
		if closeErr := reader.Close(); closeErr != nil {
			response.Diagnostics = append(response.Diagnostics, "remote root reader close failed: "+closeErr.Error())
		}
	}()
	pin, err := reader.PinRootContext(ctx)
	if err != nil {
		response.Failure = remoteprotocol.FailureResponse("root_unavailable", err)
		return response
	}
	// Retain the original rooted reader until the operation settles. Every actual
	// mutable store opener also checks this same pin before granting a handle.
	defer func() {
		response = verifyRemoteFinalPin(ctx, reader, pin, request.Operation, response)
	}()
	if err = bindRemoteResponseIdentity(request, pin, &response); err != nil {
		response.Failure = remoteprotocol.FailureResponse("identity_mismatch", err)
		return response
	}
	c.pin = &pin
	response.Capabilities = []string{"remote-v1", "existing-only-reconcile", "five-attempt-recovery", "declared-files", peercheck.OutputSilenceCapability, peercheck.InteractionVersionCapability, peercheck.UnansweredReplyCapability, connectorfeature.ExecutionBudgetFeature, peercheck.ResourceGuardCapability, remoteprotocol.DataLayoutCapability, remoteprotocol.LogsCapability, remoteprotocol.RetirementCapability}
	request.Root = response.Identity.Root
	if remoteTaskOperation(request.Operation) {
		stored, readErr := reader.ReadTaskRequest(ctx, request.TaskID)
		if failure := request.BindingFailure(stored, readErr); failure != nil {
			response.Failure = failure
			return response
		}
	}

	return c.routeRemoteOperation(ctx, request, response)
}

func verifyRemoteFinalPin(ctx context.Context, reader *taskdir.ReadOnlyStore, pin taskdir.RootPin, operation remoteprotocol.Operation, response remoteprotocol.Response) remoteprotocol.Response {
	observed, err := reader.PinRootContext(ctx)
	if err == nil && !observed.Equal(pin) {
		err = remoteprotocol.ErrIdentity
	}
	if err != nil {
		return remoteFinalPinFailure(operation, response, err)
	}
	return response
}

func (c Client) prepareRemoteRoot(ctx context.Context, operation remoteprotocol.Operation, root string) error {
	if operation != remoteprotocol.Prepare {
		return nil
	}
	store, err := c.Stores.Open(ctx, root, true, c.pin)
	if err != nil {
		return err
	}
	return store.Close()
}

// bindRemoteResponseIdentity derives the reply identity from the selected root
// pin, retaining the caller's authenticated host and accepted root identity.
func bindRemoteResponseIdentity(request remoteprotocol.Request, pin taskdir.RootPin, response *remoteprotocol.Response) error {
	response.Identity.RootID, response.Identity.RootDevice, response.Identity.RootInode = pin.RootID(), pin.Device(), pin.Inode()
	if request.Expected == nil {
		return nil
	}
	response.Identity.Host, response.Identity.Port, response.Identity.User, response.Identity.HostKey = request.Expected.Host, request.Expected.Port, request.Expected.User, request.Expected.HostKey
	if err := request.Expected.Match(response.Identity); err != nil {
		return err
	}
	response.RootPinChanged = request.Expected.PinChanged(response.Identity)
	return nil
}

func (c Client) routeRemoteOperation(ctx context.Context, request remoteprotocol.Request, response remoteprotocol.Response) remoteprotocol.Response {
	if request.Operation == remoteprotocol.Hello || request.Operation == remoteprotocol.Prepare {
		return c.probeRemoteContext(ctx, request, response)
	}
	if request.Expected == nil {
		response.Failure = remoteprotocol.FailureResponse("identity_required", remoteprotocol.ErrIdentity)
		return response
	}
	if response.RootPinChanged && !remotePassiveRequest(request) {
		response.Failure = remoteprotocol.FailureResponse("root_pin_changed", remoteprotocol.ErrIdentity)
		return response
	}
	switch request.Operation {
	case remoteprotocol.Status, remoteprotocol.Collect, remoteprotocol.Events:
		return c.Local.Observe(ctx, *c.pin, request, response, response.RootPinChanged)
	case remoteprotocol.Usage, remoteprotocol.Retire:
		return c.storageRemote(ctx, request, response)
	case remoteprotocol.Download:
		return c.downloadRemote(ctx, request, response)
	case remoteprotocol.Admit, remoteprotocol.Reconcile:
		return c.admitRemote(ctx, request, response)
	case remoteprotocol.Cancel, remoteprotocol.Reply, remoteprotocol.Steer:
		return c.Local.Observe(ctx, *c.pin, request, response, false)
	case remoteprotocol.StageBegin, remoteprotocol.StageChunk, remoteprotocol.StageCommit:
		return c.transferRemote(ctx, request, response)
	case remoteprotocol.Hello, remoteprotocol.Prepare:
		response.Failure = remoteprotocol.FailureResponse("unsupported_operation", remoteprotocol.ErrProtocol)
		return response
	}
	response.Failure = remoteprotocol.FailureResponse("unsupported_operation", remoteprotocol.ErrProtocol)
	return response
}

func remotePassiveRequest(request remoteprotocol.Request) bool {
	switch request.Operation {
	case remoteprotocol.Status, remoteprotocol.Collect, remoteprotocol.Events, remoteprotocol.Usage, remoteprotocol.Download:
		return true
	case remoteprotocol.Retire:
		return !request.Apply
	case remoteprotocol.Hello, remoteprotocol.Prepare, remoteprotocol.Admit, remoteprotocol.Reconcile, remoteprotocol.Cancel, remoteprotocol.Reply, remoteprotocol.Steer, remoteprotocol.StageBegin, remoteprotocol.StageChunk, remoteprotocol.StageCommit:
		return false
	}
	return false
}

func (c Client) verifyRemoteAdmissionInputs(ctx context.Context, intent remoteprotocol.Intent, digest string) error {
	if intent.InputSHA256 == "" {
		return nil
	}
	store, err := c.Stores.Open(ctx, intent.Destination.Root, false, c.pin)
	if err != nil {
		return err
	}
	inputErr := remoteinputsbinding.VerifyInputs(ctx, store, intent, digest)
	return errors.Join(inputErr, store.Close())
}

func remoteTaskOperation(operation remoteprotocol.Operation) bool {
	switch operation {
	case remoteprotocol.Status, remoteprotocol.Collect, remoteprotocol.Events, remoteprotocol.Cancel, remoteprotocol.Reply, remoteprotocol.Steer, remoteprotocol.Download, remoteprotocol.Usage, remoteprotocol.Retire:
		return true
	case remoteprotocol.Hello, remoteprotocol.Prepare, remoteprotocol.Admit, remoteprotocol.Reconcile, remoteprotocol.StageBegin, remoteprotocol.StageChunk, remoteprotocol.StageCommit:
		return false
	}
	return false
}

// A changed destination binding invalidates even an earlier absence receipt.
// Admission or recovery may already have progressed against the original root;
// the caller must reconcile the same identity rather than treat it as failed.
func remoteFinalPinFailure(operation remoteprotocol.Operation, response remoteprotocol.Response, cause error) remoteprotocol.Response {
	failed := remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, Identity: response.Identity, Failure: remoteprotocol.FailureResponse("root_identity_changed", cause), Diagnostics: response.Diagnostics}
	if operation == remoteprotocol.Admit || operation == remoteprotocol.Reconcile {
		failed.TaskRecord = "unknown"
		failed.Failure = remoteprotocol.FailureResponse("acceptance_unknown", errors.Join(remoteprotocol.ErrAcceptanceUnknown, cause))
	}
	return failed
}

func (c Client) probeRemoteContext(ctx context.Context, request remoteprotocol.Request, response remoteprotocol.Response) remoteprotocol.Response {
	if err := c.requireRemoteResident(ctx, response.Identity.Root); err != nil {
		response.Failure = remoteprotocol.FailureResponse("resident_not_ready", err)
		return response
	}
	if request.Provider != "" && request.Cwd != "" {
		return c.Local.Probe(ctx, *c.pin, request, response)
	}
	return response
}

func (c Client) admitRemote(ctx context.Context, request remoteprotocol.Request, response remoteprotocol.Response) remoteprotocol.Response {
	if request.Intent == nil || request.Intent.TaskID != request.TaskID {
		response.Failure = remoteprotocol.FailureResponse("invalid_intent", remoteprotocol.ErrProtocol)
		return response
	}
	intent := *request.Intent
	if err := intent.Destination.Match(response.Identity); err != nil {
		response.Failure = remoteprotocol.FailureResponse("identity_mismatch", err)
		return response
	}
	if int64(len(request.Data)) != intent.Brief.Length || taskdigest.ComputeSHA256(request.Data) != intent.Brief.SHA256 {
		response.Failure = remoteprotocol.FailureResponse("brief_mismatch", remoteprotocol.ErrConflict)
		return response
	}
	digest, err := intentrecord.Digest(intent)
	if err != nil {
		response.Failure = remoteprotocol.FailureResponse("invalid_intent", err)
		return response
	}
	request.IntentSHA256 = digest
	if retained, retired, retireErr := (retiredadmission.Proof{Stores: c.Stores, Local: c.Local}).Admit(ctx, *c.pin, request, response, nil); retireErr != nil {
		response.TaskRecord = "unknown"
		response.Failure = remoteprotocol.FailureResponse("retirement_evidence_unavailable", retireErr)
		return response
	} else if retired {
		return retained
	}
	if request.Operation == remoteprotocol.Admit {
		if err = c.requireRemoteResident(ctx, intent.Destination.Root); err != nil {
			response.Failure = remoteprotocol.FailureResponse("resident_not_ready", err)
			return response
		}
	}
	if err = c.verifyRemoteAdmissionInputs(ctx, intent, digest); err != nil {
		response.Failure = remoteprotocol.FailureResponse("input_unavailable", err)
		return response
	}
	binding := &taskremote.RemoteBinding{OriginRootID: intent.OriginRootID, IntentSHA256: digest, InputSHA256: intent.InputSHA256, OutputPaths: intent.OutputPaths, StorageLayout: intent.StorageLayout}
	return c.Local.Admit(ctx, *c.pin, request, binding, response)
}
