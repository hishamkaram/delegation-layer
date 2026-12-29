package taskdir

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/lockcontention"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/executionclosure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/testsupport/testassert"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/treefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestTryControlObservationRefusesContendedOperationWithoutWaiting(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	id := strings.Repeat("7", 32)
	owner, err := store.OpenInspectionContext(t.Context(), id, true)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, owner.Close()) })
	observer, err := store.TryOpenInspectionContext(t.Context(), id)
	testassert.Must(t, err)
	t.Cleanup(func() { testassert.Must(t, observer.Close()) })
	before := treefixture.Snapshot(t, store.Root)

	testassert.Must(t, owner.WithLock(t.Context(), func(*ControlTransaction) error {
		ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
		defer cancel()
		called := false
		readErr := observer.TryWithLock(ctx, func(*ControlTransaction) error {
			called = true
			return nil
		})
		// A wait that its own time limit cut short also reports contention, so
		// contention must be the only cause.
		if called || !lockcontention.Only(readErr) || ctx.Err() != nil {
			t.Fatalf("contended observation: called=%v err=%v context=%v", called, readErr, ctx.Err())
		}
		return nil
	}))
	if after := treefixture.Snapshot(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("read observation changed the stored tree")
	}
	testassert.Must(t, observer.TryWithLock(t.Context(), func(*ControlTransaction) error { return nil }))
}

func TestTryControlOpenMissingCreatesNothing(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	before := treefixture.Snapshot(t, store.Root)
	for _, open := range []func(context.Context, string) (*ControlDir, error){store.TryOpenInspectionContext, store.TryOpenWorkspaceOperation} {
		control, err := open(t.Context(), strings.Repeat("9", 32))
		if control != nil || !task.RecordAbsent(err) {
			t.Fatalf("missing observation = (%v, %v)", control, err)
		}
	}
	if after := treefixture.Snapshot(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("missing observation created storage")
	}
}

func TestExistingReadObservationRefusesMaintenanceContention(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	testassert.Must(t, store.maintLock.LockEX(t.Context()))
	defer func() { testassert.Must(t, store.maintLock.Unlock()) }()
	called := false
	err := store.WithExistingReadObservation(t.Context(), func(context.Context) error {
		called = true
		return nil
	})
	if called || !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("maintenance observation: called=%v err=%v", called, err)
	}
	control, err := store.TryOpenInspectionContext(t.Context(), strings.Repeat("8", 32))
	if control != nil || !errors.Is(err, task.ErrLockBusy) {
		t.Fatalf("contended open = (%v, %v)", control, err)
	}
}

func TestExistingReadObservationKeepsNestedCanonicalReaders(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	before := treefixture.Snapshot(t, store.Root)
	testassert.Must(t, store.WithExistingReadObservation(t.Context(), func(ctx context.Context) error {
		ids, err := store.TaskIDs(ctx)
		if err != nil || len(ids) != 0 {
			t.Fatalf("task candidates = (%v, %v)", ids, err)
		}
		return err
	}))
	if after := treefixture.Snapshot(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("nested read observation changed storage")
	}
	testassert.Must(t, store.maintLock.LockEXNonblockingContext(t.Context()))
	testassert.Must(t, store.maintLock.Unlock())
}

func TestLifetimeTransactionReaderCannotEscapeItsOperation(t *testing.T) {
	_, control, lifetime := newWorkspaceControlLifetime(t, time.Now().Add(-time.Minute))
	_, err := lifetime.SealLifetimeUnlaunchedContext(t.Context())
	testassert.Must(t, err)
	var escaped lifetimeread.ControlLifetimeRecords
	testassert.Must(t, control.TryWithLock(t.Context(), func(tx *ControlTransaction) error {
		var readErr error
		escaped, readErr = lifetime.TransactionReader(tx)
		if readErr != nil {
			return readErr
		}
		fence, readErr := escaped.ReadLifetimeUnlaunchedContext(t.Context())
		if readErr != nil || fence.TaskID != lifetime.identity.OperationID || fence.RootID != lifetime.identity.RootID {
			t.Fatalf("canonical fence = (%+v, %v)", fence, readErr)
		}
		return nil
	}))
	if _, err = escaped.ReadLifetimeUnlaunchedContext(t.Context()); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("escaped fence reader returned %v", err)
	}
	if _, err = escaped.ReadLifetimeIntentContext(t.Context()); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("escaped native reader returned %v", err)
	}
	if _, err = lifetime.TransactionReader(nil); !errors.Is(err, task.ErrInvalidPermit) {
		t.Fatalf("unbound reader returned %v", err)
	}
}

func TestTaskExecutionObservationReusesOrdinaryClosureAndExclusions(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	recordHandoffLifetime(t, td, lifetimeclosure.LifetimeClosureRegisteredNative)
	before := treefixture.Snapshot(t, store.Root)
	observed, err := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
	if err != nil || observed.Proof == nil || observed.Proof.Kind != executionclosure.ConnectorClosureRegisteredNative {
		t.Fatalf("ordinary closure = (%+v, %v)", observed, err)
	}
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	testassert.Must(t, err)
	defer func() { testassert.Must(t, owner.Release()) }()
	observed, err = store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
	if err != nil || observed.Proof != nil || observed.PendingReason != executionclosure.ConnectorClosureOwnerBusy {
		t.Fatalf("owned ordinary closure = (%+v, %v)", observed, err)
	}
	testassert.Must(t, owner.Release())
	if after := treefixture.Snapshot(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("ordinary closure observation changed task or lock files")
	}
}

func TestTaskPreparationObservationDoesNotCreateClosureOrOwner(t *testing.T) {
	store := storefixture.Open(t, InitStore)
	td := taskfixture.Prepared(t, store.RootID, store.CreateTask)
	before := treefixture.Snapshot(t, store.Root)
	prepared, err := store.ReadTaskPreparationOnlyContext(t.Context(), td.TaskID)
	if err != nil || !prepared {
		t.Fatalf("preparation = (%v, %v)", prepared, err)
	}
	if after := treefixture.Snapshot(t, store.Root); !reflect.DeepEqual(before, after) {
		t.Fatal("preparation observation created evidence or owner inode")
	}
	observed, err := store.ReadTaskExecutionClosureContext(t.Context(), td.TaskID)
	if err != nil || observed.Proof != nil {
		t.Fatalf("preparation became closure = (%+v, %v)", observed, err)
	}
}
