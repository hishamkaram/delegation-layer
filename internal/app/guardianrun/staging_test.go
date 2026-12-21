package guardianrun_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"

	"github.com/hishamkaram/delegation-layer/internal/guardian/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/stagename"
)

// stageCleanupFault fails the stage removal of one record's first write.
type stageCleanupFault struct {
	faultfixture.BaseFaultInjector

	mu     sync.Mutex
	target string
	fired  bool
}

func (f *stageCleanupFault) OnCleanupDestination(destination, _ string) error {
	if filepath.Base(destination) != f.target {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fired {
		return nil
	}
	f.fired = true
	return errors.New("injected stage unlink failure")
}

// A termination that became durable while its stage could not be removed is
// not a lifetime failure: the guardian replays to the durable winner and
// completes, and the orphaned stage's cleanup cause is reported once instead
// of being dropped by the successful replay.
func TestLifetimeGuardianReportsStageCleanupOfDurableTermination(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "state"))
	if err != nil {
		t.Fatal(err)
	}
	td, request := lifecyclefixture.NewAppTaskInStore(t, store, testsupport.TaskID, false, nil)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	store.SetFaultInjector(&stageCleanupFault{target: "terminated.json"})
	t.Cleanup(func() { store.SetFaultInjector(nil) })

	var mu sync.Mutex
	var reported []error
	fixture := testsupport.NewRecordFixture(
		t,
		request.RootID,
		request.TaskID,
		lifetimerecord.LifetimeOwnerTask,
		time.Now().Add(time.Minute).UTC(),
		td,
		func(ctx context.Context) (guardiansetup.Owner, error) {
			return td.AcquireLifetimeOwner(ctx)
		},
		func(options *guardiansetup.Options) {
			options.ReportStageCleanup = func(cause error) {
				mu.Lock()
				reported = append(reported, cause)
				mu.Unlock()
			}
		},
	)
	fixture.Hello(t)
	fixture.CloseTask(t)
	fixture.ReleaseWorker()
	if runErr := fixture.WaitRun(t); runErr != nil {
		t.Fatalf("guardian run = %v, want a completed lifetime", runErr)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(reported) != 1 || !errors.Is(reported[0], task.ErrStageCleanup) {
		t.Fatalf("reported stage cleanup = %v, want one stage cleanup cause", reported)
	}
	termination, err := td.ReadLifetimeTermination()
	if err != nil || !termination.ScopeEmpty {
		t.Fatalf("durable termination = %+v, %v", termination, err)
	}
	entries, err := os.ReadDir(filepath.Join(td.Dir, "lifetime"))
	if err != nil {
		t.Fatal(err)
	}
	orphans := 0
	for _, entry := range entries {
		if stagename.Recognized(entry.Name()) {
			orphans++
		}
	}
	if orphans != 1 {
		t.Fatalf("orphaned stages = %d, want the one the failed cleanup left for readers to ignore", orphans)
	}
}
