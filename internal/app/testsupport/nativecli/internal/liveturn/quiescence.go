package liveturn

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/storecustody"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	supervisorquiescence "github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Native lifetime closure is necessary, but runtime maintenance also requires
// released canonical owners and no active queue or auxiliary work. Observe that
// existing root-wide contract before starting the next normal restart.
func (l *Turn) AwaitRuntimeQuiescence(t *testing.T, ctx context.Context) {
	t.Helper()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for observations := 1; ; observations++ {
		err := l.observeRuntimeQuiescence(ctx)
		if err == nil {
			t.Logf("live Codex task %s: root-wide canonical runtime quiescence verified after %d observations", l.taskID, observations)
			return
		}
		if !supervisormaintenance.MaintenanceBusy(err) {
			t.Fatalf("post-Codex runtime quiescence failed: observations=%d class=%s cleanup_fault=%t", observations, diagnostic.ErrorClass(err), taskdir.CleanupFault(err))
		}
		// Reobserve actual readiness; no elapsed interval establishes closure.
		select {
		case <-ctx.Done():
			t.Fatalf("post-Codex runtime remained canonically busy: observations=%d class=%s", observations, diagnostic.ErrorClass(ctx.Err()))
		case <-ticker.C:
		}
	}
}

func (l *Turn) observeRuntimeQuiescence(ctx context.Context) (resultErr error) {
	if l.state != runtimeRestartLiveCodexClosed {
		return task.ErrInvalidPermit
	}
	defer func() {
		if taskdir.CleanupFault(resultErr) {
			l.observationCleanupErr = errors.Join(l.observationCleanupErr, resultErr)
		}
	}()
	if err := l.fixture.RequireIdentity(); err != nil {
		return err
	}
	err := pueue.WithExistingBootstrapLockContext(ctx, l.fixture.Root(), l.observeRuntimeQuiescenceWithLock)
	return errors.Join(err, l.fixture.RequireIdentity())
}

func (l *Turn) observeRuntimeQuiescenceWithLock(ctx context.Context) (resultErr error) {
	if err := pueue.RequireRuntimeRestartBootstrap(ctx, l.fixture.Root()); err != nil {
		return err
	}
	if err := l.fixture.RequireIdentity(); err != nil {
		return err
	}
	store, err := taskdir.OpenExistingStoreMetadataContext(ctx, l.fixture.Root(), predicate.Default())
	if err != nil {
		return err
	}
	defer func() {
		if storecustody.Retained(resultErr, store) {
			l.observationCleanupErr = errors.Join(l.observationCleanupErr, resultErr)
			return // The existing cleanup handle still borrows this exact store.
		}
		closeErr := store.Close()
		l.observationCleanupErr = errors.Join(l.observationCleanupErr, closeErr)
		resultErr = errors.Join(resultErr, closeErr)
	}()
	if store.RootID != l.fixture.RootID() {
		return taskfault.ErrIdentityMismatch
	}
	binding, found, err := bindingrecord.Read(l.fixture.Root())
	if err != nil || !found || binding.ClientExecutable != l.fixture.Client() || binding.DaemonExecutable != l.fixture.Daemon() {
		return prooferr.Classify(taskfault.ErrIdentityMismatch, err)
	}
	client, bindErr := pueue.BindSaved(ctx, binding, pueue.Options{Environment: l.fixture.Environment(), ControlOwnerExecutable: filepath.Join(l.fixture.Bin(), "delegate-run"), WaitForPendingClose: true})
	if client != nil {
		defer func() {
			closeErr := client.CloseAfterPending(resultErr)
			l.observationCleanupErr = errors.Join(l.observationCleanupErr, closeErr)
			resultErr = errors.Join(resultErr, closeErr)
		}()
	}
	if bindErr != nil {
		return bindErr
	}
	snapshot, err := client.Snapshot(ctx)
	if err != nil {
		return err
	}
	return supervisorquiescence.CheckRuntimeQuiescence(ctx, store, binding, snapshot.Jobs)
}
