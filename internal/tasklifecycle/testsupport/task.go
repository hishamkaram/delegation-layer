package testsupport

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/internal/fixturepair"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/storefixture"
)

func NewAppTestTask(t *testing.T, sealed bool) (*taskdir.Store, *taskdir.TaskDir, *taskspec.TaskRecord) {
	t.Helper()
	store := storefixture.NewStore(t)
	td, req := NewAppTaskInStore(t, store, strings.Repeat("c", 32), sealed, nil)
	return store, td, req
}

func NewAppTaskInStore(t *testing.T, store *taskdir.Store, id string, sealed bool, prior *taskspec.PriorSession) (*taskdir.TaskDir, *taskspec.TaskRecord) {
	return NewAppTaskInStoreWithSupervisorConfig(t, store, id, sealed, prior, "/tmp/app-pueue.yml")
}

func NewAppTaskInStoreWithSupervisorConfig(t *testing.T, store *taskdir.Store, id string, sealed bool, prior *taskspec.PriorSession, supervisorConfig string) (*taskdir.TaskDir, *taskspec.TaskRecord) {
	t.Helper()
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	brief := []byte("brief")
	paths := fixturepair.Paths{Provider: "/tmp/app-provider", Client: "/tmp/app-pueue", Endpoint: "unix:/tmp/app-pueue.sock", Config: supervisorConfig}
	req, meta := fixturepair.Records(store.RootID, id, cwd, brief, prior, paths)
	td, err := store.CreateTask(id, req, brief, meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if sealed {
		permit, permitErr := td.PrepareStart(0)
		if permitErr != nil {
			t.Fatal(permitErr)
		}
		t.Cleanup(func() {
			if releaseErr := permit.Release(); releaseErr != nil {
				t.Error(releaseErr)
			}
		})
		if err = permit.Consume(); err != nil {
			t.Fatal(err)
		}
		if err = td.RecordStarted(0); err != nil {
			t.Fatal(err)
		}
		if err = td.WriteRawFiles("answer\n", ""); err != nil {
			t.Fatal(err)
		}
		if _, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
			t.Fatal(err)
		}
		if err = permit.Release(); err != nil {
			t.Fatal(err)
		}
	}
	return td, req
}

func CloseAppTestTask(t *testing.T, store *taskdir.Store, td *taskdir.TaskDir) {
	t.Helper()
	if err := td.Close(); err != nil {
		t.Error(err)
	}
	if err := store.Close(); err != nil {
		t.Error(err)
	}
}
