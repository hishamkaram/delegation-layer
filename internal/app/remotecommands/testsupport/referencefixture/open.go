package referencefixture

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remote"
	remoteprotocol "github.com/hishamkaram/delegation-layer/internal/remote/protocol"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func New(t *testing.T) (*remote.Reference, *taskdir.Store) {
	t.Helper()
	store := supervisorfixtureinspection.NewInspectionStore(t)
	id := strings.Repeat("a", 32)
	reference, err := remote.OpenReference(t.Context(), store, id, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reference.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	brief := []byte("brief")
	intent := remoteprotocol.Intent{Version: remoteprotocol.ProtocolVersion, OriginRootID: store.RootID, TaskID: id, Device: "worker", Executable: "delegate", Destination: remoteprotocol.Identity{Host: "worker.example", Port: 22, User: "runner", HostKey: "SHA256:fixture", Root: store.Root, RootID: strings.Repeat("b", 32)}, Provider: "claude:print", Config: taskrequest.TaskConfig{Permission: "read-only", Budget: "1m"}, RemoteCwd: cwd, Brief: remoteprotocol.Descriptor{Name: "brief", Length: int64(len(brief)), SHA256: taskdigest.ComputeSHA256(brief)}}
	if err = reference.SaveIntent(t.Context(), intent, brief); err != nil {
		t.Fatal(err)
	}
	return reference, store
}
