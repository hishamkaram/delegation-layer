package remotecommands

import (
	"context"
	"errors"
	"io"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app/remotecommands/internal/peer"
	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	remotedownload "github.com/hishamkaram/delegation-layer/internal/remote/payload/download"
	remoteinputs "github.com/hishamkaram/delegation-layer/internal/remote/payload/inputs"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	taskpayload "github.com/hishamkaram/delegation-layer/internal/task/payload"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
)

// PayloadReader uses the existing sealed-payload download protocol. No local
// output directory, reference mutation or publication recovery is involved.
// The returned reader retains no connection, file, pipe or goroutine: each
// Coordinator.Call owns and settles its exchange before Read returns.
func (c Client) PayloadReader(ctx context.Context, root, handle string, descriptor taskpayload.PayloadDescriptor) (io.Reader, error) {
	c = c.captureEnvironment()
	if err := taskpayload.ValidatePayloadDescriptor(descriptor); err != nil {
		return nil, err
	}
	id, err := remoteprotocol.ParseHandle(handle)
	if err != nil {
		return nil, err
	}
	root, err = taskstatepath.ResolveRoot(root)
	if err != nil {
		return nil, err
	}
	reader, err := c.Stores.Read(ctx, root, nil)
	if err != nil {
		return nil, err
	}
	intent, readErr := readRemoteIntent(ctx, reader, id)
	if err = errors.Join(readErr, reader.Close()); err != nil {
		return nil, err
	}
	coordinator, err := peer.Recorded(root, intent, c.environment)
	if err != nil {
		return nil, err
	}
	digest, err := intentrecord.Digest(intent)
	if err != nil {
		return nil, err
	}
	request := remoteprotocol.Request{Version: remoteprotocol.ProtocolVersion, IntentSHA256: digest, Operation: remoteprotocol.Download, Root: intent.Destination.Root, Expected: &intent.Destination, TaskID: id, Transfer: &remoteprotocol.TransferRequest{Selector: "payload"}}
	response, err := coordinator.Call(ctx, request)
	if err != nil {
		return nil, err
	}
	expected := remoteprotocol.Descriptor{Name: descriptor.Basename, Length: descriptor.Length, SHA256: descriptor.SHA256}
	if response.Transfer == nil || response.Transfer.Availability != "available" || response.Transfer.Descriptor != expected {
		return nil, remoteprotocol.ErrProtocol
	}
	return &payloadReader{ctx: ctx, coordinator: coordinator, request: request, descriptor: expected}, nil
}

type payloadReader struct {
	ctx         context.Context
	coordinator remote.Coordinator
	request     remoteprotocol.Request
	descriptor  remoteprotocol.Descriptor
	offset      int64
}

func (r *payloadReader) Read(buffer []byte) (int, error) {
	if len(buffer) == 0 {
		return 0, nil
	}
	if r.offset == r.descriptor.Length {
		return 0, io.EOF
	}
	length := min(int64(len(buffer)), int64(remoteprotocol.MaxDataBytes), r.descriptor.Length-r.offset)
	r.request.Transfer.Offset, r.request.Transfer.Length = r.offset, length
	response, err := r.coordinator.Call(r.ctx, r.request)
	if err != nil {
		return 0, err
	}
	if response.Transfer == nil || response.Transfer.Descriptor != r.descriptor || int64(len(response.Data)) != length || response.Transfer.Offset != r.offset+length {
		return 0, remoteprotocol.ErrProtocol
	}
	n := copy(buffer, response.Data)
	r.offset += int64(n)
	return n, nil
}

func (c Client) transferRemote(ctx context.Context, request remoteprotocol.Request, response remoteprotocol.Response) remoteprotocol.Response {
	if request.Transfer == nil || request.TaskID == "" {
		response.Failure = remoteprotocol.FailureResponse("invalid_transfer", remoteprotocol.ErrProtocol)
		return response
	}
	store, err := c.Stores.Open(ctx, request.Root, false, c.pin)
	if err != nil {
		response.Failure = remoteprotocol.FailureResponse("state_unavailable", err)
		return response
	}
	response, err = remoteinputs.Stage(ctx, store, request, response)
	err = errors.Join(err, store.Close())
	if err != nil {
		response.Failure = remoteprotocol.FailureResponse("transfer_failed", err)
	}
	return response
}

func (c Client) downloadRemote(ctx context.Context, request remoteprotocol.Request, response remoteprotocol.Response) (result remoteprotocol.Response) {
	reader, err := c.Stores.Read(ctx, request.Root, c.pin)
	if err != nil {
		response.Failure = remoteprotocol.FailureResponse("state_unavailable", err)
		return response
	}
	defer func() {
		if err := reader.Close(); err != nil {
			result.Diagnostics = append(result.Diagnostics, "download reader close failed: "+err.Error())
		}
	}()
	if request.Transfer != nil && strings.HasPrefix(request.Transfer.Selector, "log:") {
		return remoteLogDownload(ctx, reader, request, response)
	}
	return remotedownload.Download(ctx, reader, request, response)
}
