package pueue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/abandonment"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/bootstraprecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainread"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/drainrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/migrationjournal"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/recoverybinding"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestAbandonReopensAdmissionForInterruptedPreparation(t *testing.T) {
	f, pin, accepted := upgradeJournalFixture(t, upgradestate.UpgradeOperationRequired)
	if _, err := f.client.checkSubmissionGate(t.Context(), nil); !errors.Is(err, upgradestate.ErrPrivateUpgradePending) {
		t.Fatalf("interrupted preparation failed to fence submissions: %v", err)
	}
	op := accepted.OperationID
	options := f.client.options
	released := accepted
	released.Phase = upgradestate.UpgradeAbandoning
	released.Abandoned = true
	err := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		got, err := AbandonPrivateUpgradeWithLock(ctx, pin, op, options)
		if err != nil || got != released {
			t.Fatalf("release=%+v err=%v", got, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if complete, gateErr := generationhistory.Complete(f.root, f.client.Binding()); gateErr != nil || !complete {
		t.Fatalf("predecessor admission remains closed: complete=%t err=%v", complete, gateErr)
	}
	if _, err = f.client.checkSubmissionGate(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if _, found, observeErr := upgradeview.Observe(t.Context(), pin, ""); observeErr != nil || found {
		t.Fatalf("active fence retained: %t %v", found, observeErr)
	}
	assertDelayedPreparationRefused(t, pin, released, options)
}

func assertDelayedPreparationRefused(t *testing.T, pin taskdir.RootPin, released upgradestate.PrivateUpgradeObservation, options Options) {
	t.Helper()
	op := released.OperationID
	err := WithExistingBootstrapLockContext(t.Context(), pin.Root(), func(ctx context.Context) error {
		verified := options
		verified.CoordinatedUpgrade = op
		if _, err := BeginCoordinatedUpgradeWithLock(ctx, pin, op, verified); !errors.Is(err, upgradestate.ErrPrivateUpgradeOperation) {
			t.Fatalf("released operation resurrected: %v", err)
		}
		next, err := BeginPrivateUpgradeWithLock(ctx, pin, upgradestate.UpgradeOperationRequired, options)
		if err != nil || next.OperationID == op {
			t.Fatalf("next preparation=%+v err=%v", next, err)
		}
		if got, replayErr := AbandonPrivateUpgradeWithLock(ctx, pin, op, options); replayErr != nil || got != released {
			t.Fatalf("replay=%+v err=%v", got, replayErr)
		}
		if _, err = AuthorizePrivateUpgradeCompletionWithLock(ctx, pin, op, options); err == nil {
			t.Fatal("delayed authorization accepted")
		}
		if _, err = AdvancePrivateUpgradeDrainWithLock(ctx, pin, op, options); err == nil {
			t.Fatal("delayed advance accepted")
		}
		if got, found, readErr := upgradeview.Observe(ctx, pin, ""); readErr != nil || !found || got != next {
			t.Fatalf("new operation changed: %+v %v", got, readErr)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAbandonLeavesIrreversibleOrUnverifiedDrainIntact(t *testing.T) {
	for _, tc := range []string{"reactive", "install granted", "authorized", "unknown birth", "changed config", "missing pair", "pending migration", "wrong operation", "resident lost"} {
		t.Run(tc, func(t *testing.T) {
			testAbandonRefusal(t, tc)
		})
	}
}

func testAbandonRefusal(t *testing.T, tc string) {
	t.Helper()
	mode := upgradestate.UpgradeOperationRequired
	if tc == "reactive" {
		mode = upgradestate.UpgradeReactive
	}
	f, pin, accepted := upgradeJournalFixture(t, mode)
	op := accepted.OperationID
	options := f.client.options
	err := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		drain, found, err := drainread.Read(pin, op)
		if err != nil || !found {
			t.Fatalf("missing drain: %v", err)
		}
		next := refusedDrain(t, tc, drain)
		switch tc {
		case "wrong operation":
			op = "upgrade-v1:22222222222222222222222222222222"
		case "resident lost":
			options.PrivateGenerationGuard = generationGuardFunc(func(context.Context, string, func() error) error { return ErrInfrastructureOwnerRequired })
		}
		if next != drain {
			if err = replacePrivateUpgrade(ctx, pin, drain, next, options); err != nil {
				return err
			}
		}
		before := fixturefiles.Tree(t, f.root)
		got, abandonErr := AbandonPrivateUpgradeWithLock(ctx, pin, op, options)
		if abandonErr == nil || got.Abandoned {
			t.Fatalf("improper release: %+v err=%v", got, abandonErr)
		}
		fixturefiles.AssertAfterUpgrade(t, f.root, before)
		if _, gateErr := f.client.checkSubmissionGate(ctx, nil); !errors.Is(gateErr, upgradestate.ErrPrivateUpgradePending) {
			t.Fatalf("lost admission fence: %v", gateErr)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAbandonRechecksPrimaryInsideResidentGuard(t *testing.T) {
	f, pin, accepted := upgradeJournalFixture(t, upgradestate.UpgradeOperationRequired)
	options := f.client.options
	reached := false
	options.PrivateGenerationGuard = generationGuardFunc(func(_ context.Context, _ string, commit func() error) error {
		reached = true
		fixturefiles.WriteBytes(t, f.client.Binding().ConfigPath, []byte("changed"))
		return commit()
	})
	err := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		_, err := AbandonPrivateUpgradeWithLock(ctx, pin, accepted.OperationID, options)
		return err
	})
	if !reached || err == nil {
		t.Fatalf("changed primary ignored: guard=%t err=%v", reached, err)
	}
	got, found, err := upgradeview.Observe(t.Context(), pin, "")
	if err != nil || !found || got != accepted {
		t.Fatalf("fence changed: %+v %v", got, err)
	}
}

func TestAbandonWaitsForDurableBusyAliasConsumers(t *testing.T) {
	f := upgradeAliasForMode(t, false, upgradestate.UpgradeOperationRequired)
	root, op := f.stored.root, f.accepted.OperationID
	err := WithExistingBootstrapLockContext(t.Context(), root, func(ctx context.Context) error {
		got, err := CheckPrivateUpgradeDrainWithLock(ctx, f.pin, op, f.options)
		if !errors.Is(err, ErrPrivateSupervisorMigrationBusy) || got != f.accepted {
			t.Fatalf("busy check=%+v err=%v", got, err)
		}
		before := fixturefiles.Tree(t, root)
		if _, err = AbandonPrivateUpgradeWithLock(ctx, f.pin, op, f.options); !errors.Is(err, ErrPrivateSupervisorMigrationBusy) {
			t.Fatalf("released busy alias: %v", err)
		}
		fixturefiles.AssertAfterUpgrade(t, root, before)
		writeUpgradeAliasReplayRows(t, f.stored.base, 0)
		got, err = CheckPrivateUpgradeDrainWithLock(ctx, f.pin, op, f.options)
		if err != nil || got != f.accepted {
			t.Fatalf("idle check issued installation grant: %+v %v", got, err)
		}
		if _, statErr := os.Stat(recoverybinding.RecordPath(root)); statErr != nil {
			t.Fatalf("check removed alias: %v", statErr)
		}
		got, err = AbandonPrivateUpgradeWithLock(ctx, f.pin, op, f.options)
		if err != nil || !got.Abandoned {
			t.Fatalf("release after idle: %+v %v", got, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	f.assertNoStartOrStop(t)
	fixturefiles.AssertMissing(t, recoverybinding.RecordPath(root))
	fixturefiles.AssertMissing(t, recoverybinding.ConfigPath(root))
	if complete, err := generationhistory.Complete(root, f.stored.client.Binding()); err != nil || !complete {
		t.Fatalf("did not resume: %v", err)
	}
}

func TestAbandonRecoversInterruptedAliasRetirement(t *testing.T) {
	f := upgradeAliasForMode(t, false, upgradestate.UpgradeOperationRequired)
	f.assertFirstBusyPublishesAlias(t)
	root, op := f.stored.root, f.accepted.OperationID
	writeUpgradeAliasReplayRows(t, f.stored.base, 0)
	err := WithExistingBootstrapLockContext(t.Context(), root, func(ctx context.Context) error {
		if err := interruptAliasRetirement(t, ctx, f); err != nil {
			return err
		}
		if observed, found, readErr := upgradeview.Observe(ctx, f.pin, op); readErr != nil || !found || observed.Abandoned || observed.Phase != upgradestate.UpgradeAbandoning {
			t.Fatalf("premature release: %+v err=%v", observed, readErr)
		}
		if _, err := AdvancePrivateUpgradeDrainWithLock(ctx, f.pin, op, f.options); !errors.Is(err, upgradestate.ErrPrivateUpgradePending) {
			t.Fatalf("advanced during release: %v", err)
		}
		path := recoverybinding.ConfigPath(root)
		data := fixturefiles.Read(t, path)
		fixturefiles.WriteBytes(t, path, []byte("conflict"))
		if _, err := AbandonPrivateUpgradeWithLock(ctx, f.pin, op, f.options); !errors.Is(err, protocol.ErrBinding) {
			t.Fatalf("overwrote unrelated alias: %v", err)
		}
		if string(fixturefiles.Read(t, path)) != "conflict" {
			t.Fatal("changed unrelated alias")
		}
		fixturefiles.WriteBytes(t, path, data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// The withdrawal is decided. An entry that stops a new listing of the state
	// root must not stop it half way.
	options := f.options
	options.PrivateMigrationAuthorizer = func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) error {
		t.Error("the repeat listed the state root again")
		return errors.New("refused entry")
	}
	retryErr := WithExistingBootstrapLockContext(t.Context(), root, func(ctx context.Context) error {
		got, err := AbandonPrivateUpgradeWithLock(ctx, f.pin, op, options)
		if err != nil || !got.Abandoned {
			t.Fatalf("retry after partial removal: %+v err=%v", got, err)
		}
		return nil
	})
	if retryErr != nil {
		t.Fatal(retryErr)
	}
	fixturefiles.AssertMissing(t, bootstraprecord.Path(root))
	fixturefiles.AssertMissing(t, recoverybinding.ConfigPath(root))
	f.assertNoStartOrStop(t)
}

func refusedDrain(t *testing.T, tc string, drain drainrecord.Record) drainrecord.Record {
	t.Helper()
	next := drain
	switch tc {
	case "install granted":
		next.Phase = upgradestate.UpgradeAwaitingInstallation
	case "authorized":
		next.Phase = upgradestate.UpgradeAuthorized
		next.CompletionAuthorization = drainrecord.OperationRef{OperationID: drain.OperationID}
	case "unknown birth":
		boot, bootErr := bootid.Current()
		if bootErr != nil {
			t.Fatal(bootErr)
		}
		next.PredecessorStart = drainrecord.PredecessorStart{Version: 1, BootID: boot}
	case "changed config":
		path := drain.Predecessor.ConfigPath
		fixturefiles.WriteBytes(t, path, append(fixturefiles.Read(t, path), '\n'))
	case "missing pair":
		if removeErr := os.Remove(drain.Predecessor.ClientExecutable); removeErr != nil {
			t.Fatal(removeErr)
		}
	case "pending migration":
		fixturefiles.WriteBytes(t, migrationjournal.Path(filepath.Dir(drain.Predecessor.ConfigPath)), []byte("{"))

	}
	return next
}

func interruptAliasRetirement(t *testing.T, ctx context.Context, f *upgradeAliasReplayFixture) error {
	t.Helper()
	root, op := f.stored.root, f.accepted.OperationID
	drain, found, err := drainread.Read(f.pin, op)
	if err != nil || !found {
		t.Fatalf("missing drain: %v", err)
	}
	next, err := checkedAbandonment(f.pin, drain, f.options)
	if err != nil {
		return err
	}
	if err = checkAbandonmentPredecessor(ctx, f.pin, next, f.options); err != nil {
		return err
	}
	if err = replacePrivateUpgrade(ctx, f.pin, drain, next, f.options); err != nil {
		return err
	}
	if err = abandonment.Retain(f.pin, next); err != nil {
		return err
	}
	if err = os.Remove(recoverybinding.RecordPath(root)); err != nil {
		return err
	}
	return nil
}

func TestAbandonRejectsConflictingOrUnreadableReceipt(t *testing.T) {
	for _, tc := range []string{"conflicting", "unreadable"} {
		t.Run(tc, func(t *testing.T) { testAbandonExistingReceipt(t, tc) })
	}
}

func testAbandonExistingReceipt(t *testing.T, tc string) {
	t.Helper()
	f, pin, accepted := upgradeJournalFixture(t, upgradestate.UpgradeOperationRequired)
	op := accepted.OperationID
	err := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		drain, found, err := drainread.Read(pin, op)
		if err != nil || !found {
			t.Fatalf("missing drain: %v", err)
		}
		next, err := checkedAbandonment(pin, drain, f.client.options)
		if err != nil {
			return err
		}
		if err = replacePrivateUpgrade(ctx, pin, drain, next, f.client.options); err != nil {
			return err
		}
		conflict := next
		conflict.Coordinated = true
		if err = abandonment.Retain(pin, conflict); err != nil {
			return err
		}
		if tc == "unreadable" {
			paths, globErr := filepath.Glob(filepath.Join(f.base, "abandoned-*.json"))
			if globErr != nil || len(paths) != 1 {
				t.Fatalf("receipt discovery: %v paths=%v", globErr, paths)
			}
			fixturefiles.WriteBytes(t, paths[0], []byte("{"))
		}
		before := fixturefiles.Tree(t, f.root)
		if _, err = AbandonPrivateUpgradeWithLock(ctx, pin, op, f.client.options); !errors.Is(err, protocol.ErrBinding) {
			t.Fatalf("release accepted invalid evidence: %v", err)
		}
		fixturefiles.AssertAfterUpgrade(t, f.root, before)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
