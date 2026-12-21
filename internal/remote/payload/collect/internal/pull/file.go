package pull

import (
	"context"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
)

// File pins the first descriptor for all subsequent chunks of one selector.
// Each download owns its request and advances it sequentially.
type File struct {
	coordinator remote.Coordinator
	request     remoteprotocol.Request
	descriptor  remoteprotocol.Descriptor
}

func Describe(ctx context.Context, coordinator remote.Coordinator, intent remoteprotocol.Intent, selector string) (*File, *remoteprotocol.TransferReceipt, error) {
	digest, err := intentrecord.Digest(intent)
	if err != nil {
		return nil, nil, err
	}
	request := remoteprotocol.Request{Version: remoteprotocol.ProtocolVersion, IntentSHA256: digest, Operation: remoteprotocol.Download, Root: intent.Destination.Root, Expected: &intent.Destination, TaskID: intent.TaskID, Transfer: &remoteprotocol.TransferRequest{Selector: selector}}
	response, err := coordinator.Call(ctx, request)
	if err != nil {
		return nil, nil, err
	}
	if response.Transfer == nil {
		return nil, nil, remoteprotocol.ErrProtocol
	}
	descriptor := response.Transfer.Descriptor
	if name, ok := strings.CutPrefix(selector, "output:"); ok && descriptor.Name != name {
		return nil, nil, remoteprotocol.ErrIdentity
	}
	return &File{coordinator: coordinator, request: request, descriptor: descriptor}, response.Transfer, nil
}

func (f *File) Chunk(ctx context.Context, offset int64) ([]byte, error) {
	f.request.Transfer.Offset = offset
	f.request.Transfer.Length = min(int64(remoteprotocol.MaxDataBytes), f.descriptor.Length-offset)
	response, err := f.coordinator.Call(ctx, f.request)
	if err != nil {
		return nil, err
	}
	if response.Transfer == nil || response.Transfer.Descriptor != f.descriptor || int64(len(response.Data)) != f.request.Transfer.Length {
		return nil, remoteprotocol.ErrProtocol
	}
	return response.Data, nil
}
