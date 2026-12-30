package pueue

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlpin"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migration"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/privatepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// This fixture owns every native Start/Wait in its one scratch root. Its
// exhaustive local collection is not a production resident-history proof.
type upgradeNativeWaitOwner struct {
	runtimeRestartTestWaitOwner
	holdPredecessor bool
}

func (owner *upgradeNativeWaitOwner) ObserveDaemonWait(ctx context.Context, _ string, expected processidentity.ProcessRef) (bool, bool, error) {
	return owner.Observe(ctx, expected, owner.holdPredecessor)
}

func upgradeNativeFixture(t *testing.T) (nativePrivateSupervisorFixture, *Client, *upgradeNativeWaitOwner, taskdir.RootPin) {
	t.Helper()
	f := newNativePrivateSupervisorFixture(t)
	owner := &upgradeNativeWaitOwner{}
	client, err := f.bindWithDaemonWaitOwner(t, func(legacy DaemonWaitOwner) DaemonWaitOwner { owner.legacy = legacy; return owner })
	if err != nil {
		t.Fatal(err)
	}
	client.options.PrivateMigrationAuthorizer = func(ctx context.Context, root string, _ supervisorref.SupervisorRef, jobs []queuestatus.Job) error {
		if root != f.stateRoot || len(jobs) != 0 {
			return ErrPrivateSupervisorMigrationBusy
		}
		return requireRuntimeRestartBootstrapEX(ctx, root)
	}
	pin, err := controlpin.Read(t.Context(), f.stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	return f, client, owner, pin
}

func prepareNativeUpgrade(t *testing.T, pin taskdir.RootPin, options Options) upgradestate.PrivateUpgradeObservation {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	var observed upgradestate.PrivateUpgradeObservation
	for _, step := range []func(context.Context) error{
		func(locked context.Context) error {
			var err error
			observed, err = BeginPrivateUpgradeWithLock(locked, pin, upgradestate.UpgradeOperationRequired, options)
			return err
		},
		func(locked context.Context) error {
			var err error
			observed, err = AdvancePrivateUpgradeDrainWithLock(locked, pin, observed.OperationID, options)
			return err
		},
		func(locked context.Context) error {
			var err error
			observed, err = AuthorizePrivateUpgradeCompletionWithLock(locked, pin, observed.OperationID, options)
			return err
		},
	} {
		if err := WithExistingBootstrapLockContext(ctx, pin.Root(), step); err != nil {
			t.Fatal(err)
		}
	}
	if observed.Phase != upgradestate.UpgradeAuthorized {
		t.Fatalf("native prepare phase = %s", observed.Phase)
	}
	return observed
}

func completeNativeUpgrade(t *testing.T, pin taskdir.RootPin, op upgradestate.UpgradeOperationID, options Options, selector CompatiblePairSelector) (upgradestate.PrivateUpgradeObservation, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	var observed upgradestate.PrivateUpgradeObservation
	err := WithExistingBootstrapLockContext(ctx, pin.Root(), func(locked context.Context) error {
		client, value, err := CompletePrivateUpgradeWithLock(locked, pin, op, selector, options)
		observed = value
		if client != nil {
			return errors.Join(err, client.CloseAfterPending(err))
		}
		return err
	})
	return observed, err
}

func TestPrivateSupervisorNativeUpgradeSamePairRefreshIsOperationBound(t *testing.T) {
	f, client, owner, pin := upgradeNativeFixture(t)
	selected := 0
	selector := func(context.Context) (string, string, error) { selected++; return f.clientPath, f.daemonPath, nil }
	first := prepareNativeUpgrade(t, pin, client.options)
	completed, err := completeNativeUpgradeAfterOwnedWait(t, pin, first.OperationID, client.options, selector, owner)
	if err != nil || !completed.Completed {
		t.Fatalf("same-pair completion: %+v err=%v", completed, err)
	}
	assertNativeUpgradeFreshBirth(t, owner, 0, 1)
	for range 2 {
		replayed, replayErr := completeNativeUpgrade(t, pin, first.OperationID, client.options, selector)
		if replayErr != nil || replayed != completed || owner.Count() != 2 || selected != 1 {
			t.Fatalf("completed OP replay restarted: %+v starts=%d selections=%d err=%v", replayed, owner.Count(), selected, replayErr)
		}
	}
	second := prepareNativeUpgrade(t, pin, client.options)
	if second.OperationID == first.OperationID {
		t.Fatal("fresh prepare reused completed OP")
	}
	if _, err = completeNativeUpgradeAfterOwnedWait(t, pin, second.OperationID, client.options, selector, owner); err != nil {
		t.Fatal(err)
	}
	assertNativeUpgradeFreshBirth(t, owner, 1, 2)
	history, found, err := migrationhistory.Read(filepath.Join(f.stateRoot, privatepath.SupervisorDirectory))
	if err != nil || !found || len(history.Migrations) != 2 {
		t.Fatalf("refresh history: found=%t len=%d err=%v", found, len(history.Migrations), err)
	}
	identity := migration.ForBinding(client.Binding())
	if edge, err := history.EdgeFound(t.Context(), identity, identity); err != nil || edge {
		t.Fatalf("same-binding refresh became installation edge: edge=%t err=%v", edge, err)
	}
}

// Shutdown acknowledgement may precede the real predecessor Wait. Observe its
// exact completion outside bootstrap EX, then resume once with the pinned OP.
// Any other pending/fault is returned, never blindly retried.
func completeNativeUpgradeAfterOwnedWait(t *testing.T, pin taskdir.RootPin, op upgradestate.UpgradeOperationID, options Options, selector CompatiblePairSelector, owner *upgradeNativeWaitOwner) (upgradestate.PrivateUpgradeObservation, error) {
	t.Helper()
	startsBefore := owner.Count()
	observed, err := completeNativeUpgrade(t, pin, op, options, selector)
	var pending *upgradestate.PrivateUpgradeError
	if !errors.As(err, &pending) || pending.ReasonCode != "predecessor_wait_pending" {
		return observed, err
	}
	if owner.Count() != startsBefore {
		t.Fatal("unfinished predecessor Wait admitted successor Start")
	}
	record, found, readErr := migrationjournal.Read(filepath.Join(pin.Root(), privatepath.SupervisorDirectory))
	if readErr != nil || !found || record.LegacyStopped {
		t.Fatalf("pending actual Wait published predecessor closure: found=%t err=%v", found, readErr)
	}
	if !joinDaemonWait(t, owner.Done(startsBefore-1)) {
		t.Fatal("actual predecessor Wait did not close outside EX")
	}
	return completeNativeUpgrade(t, pin, op, options, func(context.Context) (string, string, error) {
		t.Fatal("Wait-settled resume reselected pinned pair")
		return "", "", protocol.ErrConfiguration
	})
}

func assertNativeUpgradeFreshBirth(t *testing.T, owner *upgradeNativeWaitOwner, before, after int) {
	t.Helper()
	if owner.Count() != after+1 {
		t.Fatalf("native Starts=%d want=%d", owner.Count(), after+1)
	}
	old, err := awaitDaemonBirth(t, owner.Birth(before))
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := awaitDaemonBirth(t, owner.Birth(after))
	if err != nil {
		t.Fatal(err)
	}
	same, err := processidentity.SameProcess(old, fresh)
	if err != nil || same {
		t.Fatalf("refresh did not change native incarnation: same=%t err=%v", same, err)
	}
	if !joinDaemonWait(t, owner.Done(before)) {
		t.Fatal("predecessor actual Wait did not close")
	}
	if present, err := processwatch.ProcessPresent(old); err != nil || present {
		t.Fatalf("predecessor remains present: present=%t err=%v", present, err)
	}
}

func TestPrivateSupervisorNativeUpgradeWaitPrecedesAbsenceFallback(t *testing.T) {
	f, client, owner, pin := upgradeNativeFixture(t)
	owner.holdPredecessor = true
	prepared := prepareNativeUpgrade(t, pin, client.options)
	selector := func(context.Context) (string, string, error) { return f.clientPath, f.daemonPath, nil }
	if _, err := completeNativeUpgrade(t, pin, prepared.OperationID, client.options, selector); !errors.Is(err, upgradestate.ErrPrivateUpgradePending) {
		t.Fatalf("unfinished Wait did not hold fence: %v", err)
	}
	if owner.Count() != 1 {
		t.Fatal("native absence bypassed predecessor Wait")
	}
	pending, found, err := migrationjournal.Read(filepath.Join(f.stateRoot, privatepath.SupervisorDirectory))
	if err != nil || !found || pending.LegacyStopped {
		t.Fatalf("unfinished Wait published closure: %+v found=%t err=%v", pending, found, err)
	}
	owner.holdPredecessor = false
	if !joinDaemonWait(t, owner.Done(0)) {
		t.Fatal("predecessor actual Wait did not close outside EX")
	}
	if _, err = completeNativeUpgrade(t, pin, prepared.OperationID, client.options, func(context.Context) (string, string, error) {
		t.Fatal("resume reselected pinned pair")
		return "", "", protocol.ErrConfiguration
	}); err != nil {
		t.Fatal(err)
	}
	assertNativeUpgradeFreshBirth(t, owner, 0, 1)
}
