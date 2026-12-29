package operation

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
	"github.com/hishamkaram/delegation-layer/internal/task/lockcontention"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"

	settlementrecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/maintenance"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

// observeInspectionLifetime reports an operation's lifetime through the
// production maintenance reader, as a report of current state.
func observeInspectionLifetime(ctx context.Context, store *taskdir.Store, id string, observe func(lifetimeread.ControlLifetimeObservation) error) error {
	return ObserveMaintenanceContext(ctx, store, id, settlementrecord.MaintenanceQueue{}, nil, taskdir.ObserveControlReads, func(observation MaintenanceObservation) error {
		return observe(observation.Lifetime)
	})
}

func TestObserveInspectionLifetimeKeepsCanonicalFenceAndScopedReader(t *testing.T) {
	store, request, binding := opfixture.New(t)
	binding.RunnerOwnership = taskmeta.RunnerOwnershipManaged
	binding.WorkerExitProof = contract.WorkerExitProofGuardianWaitV1
	operation, err := OpenOperation(store, request, binding, time.Now().Add(-time.Hour))
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, operation.Close()) })
	_, err = operation.SealLifetimeUnlaunchedContext(t.Context())
	opfixture.Must(t, err)
	var escaped lifetimeread.ControlLifetimeRecords
	err = observeInspectionLifetime(t.Context(), store, request.TaskID, func(observation lifetimeread.ControlLifetimeObservation) error {
		if !observation.OwnerPresent || observation.PreparationOnly {
			t.Fatalf("fence observation = %+v", observation)
		}
		escaped = observation.Records
		fence, readErr := observation.Records.ReadLifetimeUnlaunchedContext(t.Context())
		if readErr != nil || fence.RootID != store.RootID || fence.TaskID != request.TaskID {
			t.Fatalf("observed canonical fence = (%+v, %v)", fence, readErr)
		}
		return nil
	})
	opfixture.Must(t, err)
	if _, err = escaped.ReadLifetimeUnlaunchedContext(t.Context()); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("escaped reader returned %v", err)
	}
}

func TestObserveInspectionLifetimeDoesNotWaitForOwnerOrOperation(t *testing.T) {
	store, request, binding := opfixture.New(t)
	operation, err := OpenOperation(store, request, binding, time.Now())
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, operation.Close()) })
	owner, err := operation.AcquireLifetimeOwner(t.Context())
	opfixture.OwnLifetime(t, owner)
	opfixture.Must(t, err)
	assertBusy := func() {
		ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
		defer cancel()
		called := false
		readErr := observeInspectionLifetime(ctx, store, request.TaskID, func(lifetimeread.ControlLifetimeObservation) error {
			called = true
			return nil
		})
		// A wait that its own time limit cut short also reports contention, so
		// contention must be the only cause.
		if called || !lockcontention.Only(readErr) || ctx.Err() != nil {
			t.Fatalf("busy observation: called=%v err=%v ctx=%v", called, readErr, ctx.Err())
		}
	}
	assertBusy()
	opfixture.Must(t, owner.Release())
	opfixture.Must(t, operation.control.WithLock(t.Context(), func(*taskdir.ControlTransaction) error {
		assertBusy()
		return nil
	}))
}
