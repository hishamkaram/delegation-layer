package taskqueue

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair/internal/repairfixture"
	fixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestQueuedRunnerMigrationRecordsLegacyOwnership(t *testing.T) {
	root := filepath.Join(fixturepaths.CanonicalTempDir(t), "state")
	store, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(root, ".supervisor", "delegate-run")
	fixtureexecutable.WriteExecutable(t, runner, "managed state runner")
	td, req, _ := newLegacyRunnerTask(t, store, runner)
	defer repairfixture.CloseTask(t, store, td)

	replacement := queueprotocol.RunnerCommandReplacement{TaskID: req.TaskID, OldRunner: runner}
	if err = RecordQueued(context.Background(), store, []queueprotocol.RunnerCommandReplacement{replacement}); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(runner); err != nil {
		t.Fatal(err)
	}
	if err = RecordQueued(context.Background(), store, []queueprotocol.RunnerCommandReplacement{replacement}); err != nil {
		t.Fatalf("repeat migration required the removed legacy runner: %v", err)
	}
	if recorded, err := td.HasManagedRunnerMigration(); err != nil || !recorded {
		t.Fatalf("queued runner migration receipt = %v, err=%v", recorded, err)
	}
}

func newLegacyRunnerTask(t *testing.T, store *taskdir.Store, runner string) (*taskdir.TaskDir, *taskspec.TaskRecord, *taskmeta.MetaRecord) {
	t.Helper()
	return repairfixture.NewTask(t, store, runner, "")
}
