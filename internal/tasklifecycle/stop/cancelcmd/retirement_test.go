package cancelcmd_test

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskretirement "github.com/hishamkaram/delegation-layer/internal/task/retirement"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/retirementtest"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/stop/cancelcmd"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// cancelWriterGate pauses the stop writer once, at the tasks/ directory
// barrier that precedes its task-directory component.
type cancelWriterGate struct {
	faultfixture.BaseFaultInjector
	tasks   string
	reached chan struct{}
	release chan struct{}
	once    sync.Once
}

func (g *cancelWriterGate) OnDirBarrier(path string) error {
	if path == g.tasks {
		g.once.Do(func() {
			close(g.reached)
			<-g.release
		})
	}
	return nil
}

// A cancel whose stop writer resumes after retention retired the task reports
// only the retirement: no absence from later reads joins it, so callers keep
// the task_pruned classification.
func TestCancelRacingRetirementReportsOnlyThePrunedTask(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	retirementtest.CloseLifetime(t, td, lifetimerecord.LifetimeTerminationBudget)
	retirementtest.EnableRetention(t, store)
	gate := &cancelWriterGate{tasks: filepath.Join(store.Root, "tasks"), reached: make(chan struct{}), release: make(chan struct{})}
	store.SetFaultInjector(gate)
	defer store.SetFaultInjector(nil)
	done := make(chan error, 1)
	go func() {
		_, err := cancelcmd.CancelWithRequestIDContext(context.Background(), store.Root, td, "", pueue.Options{}, installation.ExecutableLookup{}, nil)
		done <- err
	}()
	select {
	case <-gate.reached:
	case err := <-done:
		t.Fatalf("cancel finished before its stop writer reached the task directory: %v", err)
	}
	retirementtest.RetireClosed(t, store, td.TaskID)
	close(gate.release)
	err := <-done
	if !prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, taskretirement.ErrTaskPruned) }) {
		t.Fatalf("cancel racing retirement = %v, want only %v", err, taskretirement.ErrTaskPruned)
	}
}
