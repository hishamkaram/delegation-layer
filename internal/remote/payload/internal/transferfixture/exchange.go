package transferfixture

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote/intentrecord"
	remoteinputs "github.com/hishamkaram/delegation-layer/internal/remote/payload/inputs"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	remotewire "github.com/hishamkaram/delegation-layer/internal/remote/wire"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type remoteFileExchange struct {
	store        *taskdir.Store
	loseChunkAck bool
}

func NewExchange(store *taskdir.Store, loseChunkAck bool) *remoteFileExchange {
	return &remoteFileExchange{store: store, loseChunkAck: loseChunkAck}
}

func (e *remoteFileExchange) Call(ctx context.Context, request remoteprotocol.Request) (remoteprotocol.Response, error) {
	// Exercise the actual wire preparation; Manifest is intentionally not JSON.
	var wire bytes.Buffer
	writer := remotewire.Framer{Writer: &wire}
	if err := writer.WriteRequest(request); err != nil {
		return remoteprotocol.Response{}, err
	}
	reader := remotewire.Framer{Reader: &wire}
	received, err := reader.ReadRequest()
	if err != nil {
		return remoteprotocol.Response{}, err
	}
	response := remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, Identity: *received.Expected}
	response, err = remoteinputs.Stage(ctx, e.store, received, response)
	if err != nil {
		return remoteprotocol.Response{}, err
	}
	if received.Operation == remoteprotocol.StageChunk && e.loseChunkAck {
		e.loseChunkAck = false
		return remoteprotocol.Response{}, errors.New("nonretryable injected lost acknowledgment")
	}
	return response, nil
}

func Intent(t *testing.T, origin, destination *taskdir.Store, id string, manifest filemanifest.Manifest) remoteprotocol.Intent {
	t.Helper()
	inputSHA, err := filemanifest.ManifestSHA256(manifest)
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := remotedata.InputWorkspace(taskremote.RemoteDataLegacy, destination.Root, destination.RootID, id)
	if err != nil {
		t.Fatal(err)
	}
	return remoteprotocol.Intent{Version: remoteprotocol.ProtocolVersion, OriginRootID: origin.RootID, TaskID: id, Device: "worker", Executable: "delegate", Destination: remoteprotocol.Identity{Host: "example", Port: 22, User: "user", HostKey: "SHA256:fixture", Root: destination.Root, RootID: destination.RootID}, Provider: "claude:print", Config: taskrequest.TaskConfig{Permission: "read-only", Budget: "1m"}, RemoteCwd: cwd, Brief: remoteprotocol.Descriptor{Name: "brief", Length: 5, SHA256: taskdigest.ComputeSHA256([]byte("brief"))}, InputSHA256: inputSHA}
}

func MustDigest(t *testing.T, intent remoteprotocol.Intent) string {
	t.Helper()
	digest, err := intentrecord.Digest(intent)
	if err != nil {
		t.Fatal(err)
	}
	return digest
}
