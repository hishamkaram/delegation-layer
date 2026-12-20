package remotefixture

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/remotedata"
	taskremote "github.com/hishamkaram/delegation-layer/internal/task/remotebinding"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func Create(t *testing.T) (*taskdir.Store, taskspec.TaskRecord) {
	t.Helper()
	owner, seed, original := testsupport.NewAppTestTask(t, false)
	_, meta, err := seed.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	req := *original
	req.TaskID = strings.Repeat("a", 32)
	req.Remote = &taskremote.RemoteBinding{StorageLayout: taskremote.RemoteDataOrganized, OriginRootID: strings.Repeat("b", 32), IntentSHA256: strings.Repeat("c", 64), InputSHA256: strings.Repeat("d", 64)}
	root, err := remotedata.Open(2, owner.Root, owner.RootID, req.TaskID, remotedata.Inputs, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(root.Mkdir("workspace", 0o700), root.Close()); err != nil {
		t.Fatal(err)
	}
	req.CanonicalCwd, err = remotedata.InputWorkspace(2, owner.Root, owner.RootID, req.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	meta.TaskID, meta.SpecSHA256 = req.TaskID, ""
	td, err := owner.CreateTask(req.TaskID, &req, []byte("brief"), meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if e := td.Close(); e != nil {
			t.Error(e)
		}
	})

	return owner, req
}
