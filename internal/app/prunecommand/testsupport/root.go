package testsupport

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	prunefixture "github.com/hishamkaram/delegation-layer/internal/app/prunefacts/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// State is a temporary state root with a published bootstrap lock, so
// the supervisor queue is observed through the injected snapshot.
type State struct {
	Store *taskdir.Store
	Root  string
	Jobs  []queuestatus.Job
	// clock is the fixed invocation time; every fixture task closed before it.
	Clock time.Time
}

func New(t *testing.T) *State {
	t.Helper()
	store := prunefixture.NewStore(t)
	supervisorDir := filepath.Join(store.Root, ".supervisor")
	if err := os.MkdirAll(supervisorDir, 0o700); err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, filepath.Join(supervisorDir, "bootstrap.lock"), nil)
	return &State{Store: store, Root: store.Root, Clock: time.Now().UTC().Add(48 * time.Hour)}
}

// task creates a private-supervisor task; neverStarted fences it closed.
func (f *State) Task(t *testing.T, neverStarted bool) string {
	t.Helper()
	id := strings.Repeat(fmt.Sprintf("%x", len(f.TaskIDs(t))+1), 32)[:32]
	td, _ := lifecyclefixture.NewAppTaskInStoreWithSupervisorConfig(t, f.Store, id, false, nil, supervisorroot.ConfigPath(f.Root))
	if neverStarted {
		proven, _, err := td.FenceUnlaunchedTaskContext(t.Context())
		if err != nil || !proven {
			t.Fatalf("never-started fixture: proven=%t err=%v", proven, err)
		}
	}
	if err := td.Close(); err != nil {
		t.Fatal(err)
	}
	return id
}

func (f *State) TaskIDs(t *testing.T) []string {
	t.Helper()
	ids, err := f.Store.TaskIDs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

func (f *State) QueueRow(id string) {
	label := "delegate:" + f.Store.RootID + ":" + id
	f.Jobs = append(f.Jobs, queuestatus.Job{ID: int64(len(f.Jobs)), Label: &label, State: queueprotocol.StateEnded})
}

func (f *State) RequireRetired(t *testing.T, id string, retired bool) {
	t.Helper()
	_, statErr := os.Lstat(filepath.Join(f.Root, "tasks", id))
	record, err := f.Store.ReadTaskRetirementContext(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if retired && (!errors.Is(statErr, fs.ErrNotExist) || record == nil) {
		t.Fatalf("task %s not retired: stat=%v record=%+v", id, statErr, record)
	}
	if !retired && (statErr != nil || record != nil) {
		t.Fatalf("refused task %s changed: stat=%v record=%+v", id, statErr, record)
	}
}
