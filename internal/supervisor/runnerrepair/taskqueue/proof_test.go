package taskqueue

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair/internal/repairfixture"
	fixtureexecutable "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	fixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// A queued row is rewritten on the task records read to plan it. Whether
// the managed ownership comes from an existing migration receipt or from
// explicit metadata, the queue migration proves those records first: with
// the proof failing it reports uncertain durability, and it succeeds once
// the proof recovers.
func TestQueuedRunnerMigrationProvesTheTaskRecordsItRewritesOn(t *testing.T) {
	for name, ownership := range map[string]string{"existing migration receipt": "", "explicit managed ownership": taskmeta.RunnerOwnershipManaged} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(fixturepaths.CanonicalTempDir(t), "state")
			store, err := taskdir.InitStore(root)
			if err != nil {
				t.Fatal(err)
			}
			runner := filepath.Join(root, ".supervisor", "delegate-run")
			fixtureexecutable.WriteExecutable(t, runner, "managed state runner")
			td, req, _ := repairfixture.NewTask(t, store, runner, ownership)
			defer repairfixture.CloseTask(t, store, td)
			replacements := []queueprotocol.RunnerCommandReplacement{{TaskID: req.TaskID, OldRunner: runner}}
			if ownership == "" {
				if err = RecordQueued(context.Background(), store, replacements); err != nil {
					t.Fatal(err)
				}
			}
			store.SetFaultInjector(&repairfixture.TaskBarrier{Directory: td.Dir})
			err = RecordQueued(context.Background(), store, replacements)
			store.SetFaultInjector(nil)
			if !errors.Is(err, prooferr.ErrUncertainDurability) {
				t.Fatalf("queue migration over unproven task records = %v, want uncertain durability", err)
			}
			if err = RecordQueued(context.Background(), store, replacements); err != nil {
				t.Fatalf("queue migration after the proof recovered: %v", err)
			}
		})
	}
}
