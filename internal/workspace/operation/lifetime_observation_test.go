package operation

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task/lockcontention"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
)

func TestObserveWorkspaceLifetimeReusesCanonicalFenceAndRejectsEscape(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	operation := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('7'), time.Now().Add(-time.Minute)))
	_, err := operation.SealLifetimeUnlaunchedContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var escaped lifetimeread.ControlLifetimeRecords
	err = ObserveLifetimeContext(t.Context(), store, operation.Request().OperationID, taskdir.ProveControlReads, func(observation lifetimeread.ControlLifetimeObservation) error {
		if !observation.OwnerPresent || observation.PreparationOnly {
			t.Fatalf("fence observation = %+v", observation)
		}
		escaped = observation.Records
		fence, readErr := observation.Records.ReadLifetimeUnlaunchedContext(t.Context())
		if readErr != nil || fence.RootID != store.RootID || fence.TaskID != operation.Request().OperationID {
			t.Fatalf("workspace fence = (%+v, %v)", fence, readErr)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = escaped.ReadLifetimeUnlaunchedContext(t.Context()); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("escaped reader returned %v", err)
	}
}

func TestObserveWorkspaceLifetimeDoesNotWaitAndPreservesPreparation(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	operation := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('8'), time.Now().Add(time.Minute)))
	_, err := operation.SubmissionPermit(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err = ObserveLifetimeContext(t.Context(), store, operation.Request().OperationID, taskdir.ProveControlReads, func(observation lifetimeread.ControlLifetimeObservation) error {
		if !observation.PreparationOnly {
			t.Fatal("request and submission guard were not preparation-only")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	owner, err := operation.TryAcquireLifetimeOwner(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := owner.Release(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	called := false
	err = ObserveLifetimeContext(ctx, store, operation.Request().OperationID, taskdir.ProveControlReads, func(lifetimeread.ControlLifetimeObservation) error {
		called = true
		return nil
	})
	// A wait that its own time limit cut short also reports contention, so
	// contention must be the only cause.
	if called || !lockcontention.Only(err) || ctx.Err() != nil {
		t.Fatalf("owned observation: called=%v err=%v ctx=%v", called, err, ctx.Err())
	}
}

// workspaceBarrierCount counts directory barriers.
type workspaceBarrierCount struct {
	faultfixture.BaseFaultInjector
	barriers int
}

func (c *workspaceBarrierCount) OnDirBarrier(string) error {
	c.barriers++
	return nil
}

// A report of a workspace operation's lifetime reads the fence without any
// barrier; a caller that acts on the same fence proves it.
func TestObserveWorkspaceLifetimeSyncsOnlyForACallerThatActs(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	operation := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('9'), time.Now().Add(-time.Minute)))
	if _, err := operation.SealLifetimeUnlaunchedContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	readFence := func(observation lifetimeread.ControlLifetimeObservation) error {
		_, err := observation.Records.ReadLifetimeUnlaunchedContext(t.Context())
		return err
	}
	count := &workspaceBarrierCount{}
	store.SetFaultInjector(count)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	if err := ObserveLifetimeContext(t.Context(), store, operation.Request().OperationID, taskdir.ObserveControlReads, readFence); err != nil || count.barriers != 0 {
		t.Fatalf("report of the fence = %v with %d barriers, want none", err, count.barriers)
	}
	if err := ObserveLifetimeContext(t.Context(), store, operation.Request().OperationID, taskdir.ProveControlReads, readFence); err != nil || count.barriers == 0 {
		t.Fatalf("acting read of the fence = %v with %d barriers, want its proof", err, count.barriers)
	}
}
