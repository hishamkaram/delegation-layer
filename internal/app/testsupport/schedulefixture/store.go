package schedulefixture

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	schedulerequest "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/request"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

const ID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func New(t *testing.T) (string, contract.Store, contract.Definition) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	state, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := state.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	store, err := scheduler.OpenOrInitialize(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	})
	definition := contract.Definition{DefinitionHeader: contract.DefinitionHeader{
		ScheduleID: ID, CreatedAt: time.Now().UTC().Add(-time.Hour), Cron: "0 9 * * *", Timezone: "UTC",
		Request: schedulerequest.Request{Auto: true, CanonicalCwd: t.TempDir()},
	}, Brief: []byte("private brief content")}
	if err := store.CreateSchedule(t.Context(), definition); err != nil {
		t.Fatal(err)
	}
	return root, store, definition
}
