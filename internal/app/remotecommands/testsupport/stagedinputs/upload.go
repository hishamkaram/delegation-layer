package stagedinputs

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	remoteinputs "github.com/hishamkaram/delegation-layer/internal/remote/payload/inputs"
	remotesnapshot "github.com/hishamkaram/delegation-layer/internal/remote/payload/snapshot"
	remoteupload "github.com/hishamkaram/delegation-layer/internal/remote/payload/upload"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	"github.com/hishamkaram/delegation-layer/internal/remote/testsupport/transferbudget"
	remotewire "github.com/hishamkaram/delegation-layer/internal/remote/wire"
	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	filemanifest "github.com/hishamkaram/delegation-layer/internal/remotefiles/manifest"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// stageExchange serves the staging protocol from a real destination store,
// through the wire framing that prepares each request.
type stageExchange struct{ destination *taskdir.Store }

func (e stageExchange) Call(ctx context.Context, request remoteprotocol.Request) (remoteprotocol.Response, error) {
	var wire bytes.Buffer
	if err := (remotewire.Framer{Writer: &wire}).WriteRequest(request); err != nil {
		return remoteprotocol.Response{}, err
	}
	received, err := (remotewire.Framer{Reader: &wire}).ReadRequest()
	if err != nil {
		return remoteprotocol.Response{}, err
	}
	return remoteinputs.Stage(ctx, e.destination, received, remoteprotocol.Response{Version: remoteprotocol.ProtocolVersion, Identity: *received.Expected})
}

func Stage(t *testing.T, origin, destination *taskdir.Store, id string, brief []byte) remoteprotocol.Intent {
	t.Helper()
	ctx := transferbudget.Context(t)
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "input.txt"), []byte("staged"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest, snapshot, err := remotesnapshot.PrepareSnapshot(ctx, origin, id, source, []string{"input.txt"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := snapshot.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	inputSHA, err := filemanifest.ManifestSHA256(manifest)
	if err != nil {
		t.Fatal(err)
	}
	cwd, err := remotedata.InputWorkspace(taskremote.RemoteDataLegacy, destination.Root, destination.RootID, id)
	if err != nil {
		t.Fatal(err)
	}
	intent := remoteprotocol.Intent{Version: remoteprotocol.ProtocolVersion, OriginRootID: origin.RootID, TaskID: id, Device: "worker", Executable: "delegate", Destination: remoteprotocol.Identity{Host: "worker.example", Port: 22, User: "runner", HostKey: "SHA256:fixture", Root: destination.Root, RootID: destination.RootID}, Provider: "claude:print", Config: taskrequest.TaskConfig{Permission: "read-only", Budget: "1m"}, RemoteCwd: cwd, Brief: remoteprotocol.Descriptor{Name: "brief", Length: int64(len(brief)), SHA256: taskdigest.ComputeSHA256(brief)}, InputSHA256: inputSHA}
	if _, err = remoteupload.UploadInputs(ctx, remote.Coordinator{Exchange: stageExchange{destination}}, intent, manifest, snapshot); err != nil {
		t.Fatal(err)
	}
	return intent
}
