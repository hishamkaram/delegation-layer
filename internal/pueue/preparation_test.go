package pueue

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/controlpin"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/fixturefiles"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestCoordinatedPreparationBindsEveryActiveOperation(t *testing.T) {
	f, _ := runtimeRestartJournalFixture(t)
	pin, pinErr := controlpin.Read(t.Context(), f.root)
	if pinErr != nil {
		t.Fatal(pinErr)
	}
	fixturefiles.WriteBytes(t, filepath.Join(f.base, "ready"), nil)
	op := upgradestate.UpgradeOperationID("upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")

	calls := 0
	ordinary := f.client.options
	ordinary.PrivateMigrationAuthorizer = func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) error {
		calls++
		return nil
	}
	verified := ordinary
	verified.CoordinatedUpgrade = op

	accepted := assertCoordinatedBegin(t, pin, verified, ordinary)
	if calls != 0 {
		t.Fatal("unauthorized request reached live queue")
	}
	checkErr := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		if got, err := CheckPrivateUpgradeDrainWithLock(ctx, pin, op, verified); err != nil || got != accepted || calls != 1 {
			t.Fatalf("queue check=%+v calls=%d err=%v", got, calls, err)
		}
		if got, err := AuthorizePrivateUpgradeCompletionWithLock(ctx, pin, op, verified); !errors.Is(err, upgradestate.ErrPrivateUpgradePending) || got != accepted {
			t.Fatalf("check granted authorization: %+v %v", got, err)
		}
		if got, err := AdvancePrivateUpgradeDrainWithLock(ctx, pin, op, verified); err != nil || got.Phase != upgradestate.UpgradeAwaitingInstallation || calls != 2 {
			t.Fatalf("advance did not recheck queue: %+v %v", got, err)
		}
		assertAuthorizationRequiresCoordinator(t, ctx, pin, verified, ordinary)
		return nil
	})
	if checkErr != nil {
		t.Fatal(checkErr)
	}
}

func TestCoordinatedAbandonmentSurvivesLostAcknowledgement(t *testing.T) {
	f, _ := runtimeRestartJournalFixture(t)
	pin, pinErr := controlpin.Read(t.Context(), f.root)
	if pinErr != nil {
		t.Fatal(pinErr)
	}
	op := upgradestate.UpgradeOperationID("upgrade-v1:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	options := f.client.options
	options.CoordinatedUpgrade = op
	lost := errors.New("reply lost")
	err := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		if _, err := BeginCoordinatedUpgradeWithLock(ctx, pin, op, options); err != nil {
			return err
		}
		failed := options
		failed.PrivateGenerationGuard = generationGuardFunc(func(_ context.Context, _ string, commit func() error) error { return errors.Join(commit(), lost) })
		_, err := AbandonPrivateUpgradeWithLock(ctx, pin, op, failed)
		return err
	})
	if !errors.Is(err, lost) {
		t.Fatalf("guard fault lost: %v", err)
	}
	durable, found, err := upgradeview.Observe(t.Context(), pin, op)
	if err != nil || !found || !durable.Abandoned || !durable.Coordinated || durable.Completed {
		t.Fatalf("no exact durable release: %+v %v", durable, err)
	}
	retryErr := WithExistingBootstrapLockContext(t.Context(), f.root, func(ctx context.Context) error {
		if got, err := AbandonPrivateUpgradeWithLock(ctx, pin, op, options); err != nil || got != durable {
			t.Fatalf("replay=%+v err=%v", got, err)
		}
		if _, err := BeginCoordinatedUpgradeWithLock(ctx, pin, op, options); !errors.Is(err, upgradestate.ErrPrivateUpgradeOperation) {
			t.Fatalf("retained operation resurrected: %v", err)
		}
		return nil
	})
	if retryErr != nil {
		t.Fatal(retryErr)
	}
}

func assertUnverifiedCoordinatorRefused(t *testing.T, ctx context.Context, pin taskdir.RootPin, op upgradestate.UpgradeOperationID, ordinary Options) {
	t.Helper()
	wrong := upgradestate.UpgradeOperationID("upgrade-v1:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb")
	other := ordinary
	other.CoordinatedUpgrade = wrong
	before := fixturefiles.Tree(t, pin.Root())
	if _, err := BeginCoordinatedUpgradeWithLock(ctx, pin, wrong, other); !errors.Is(err, upgradestate.ErrPrivateUpgradeOperation) {
		t.Fatalf("another coordinator attached to operation: %v", err)
	}
	if _, err := BeginPrivateUpgradeWithLock(ctx, pin, upgradestate.UpgradeOperationRequired, ordinary); !errors.Is(err, upgradestate.ErrPrivateUpgradeOperation) {
		t.Fatalf("uncoordinated begin: %v", err)
	}
	for _, options := range []Options{ordinary, other} {
		if _, err := CheckPrivateUpgradeDrainWithLock(ctx, pin, op, options); !errors.Is(err, upgradestate.ErrPrivateUpgradeOperation) {
			t.Fatalf("unverified check: %v", err)
		}
		if _, err := AdvancePrivateUpgradeDrainWithLock(ctx, pin, op, options); !errors.Is(err, upgradestate.ErrPrivateUpgradeOperation) {
			t.Fatalf("unverified advance: %v", err)
		}
		if _, err := AbandonPrivateUpgradeWithLock(ctx, pin, op, options); !errors.Is(err, upgradestate.ErrPrivateUpgradeOperation) {
			t.Fatalf("unverified abandon: %v", err)
		}
	}
	fixturefiles.AssertAfterUpgrade(t, pin.Root(), before)
}

func assertCoordinatedBegin(t *testing.T, pin taskdir.RootPin, verified, ordinary Options) upgradestate.PrivateUpgradeObservation {
	t.Helper()
	op := verified.CoordinatedUpgrade
	var accepted upgradestate.PrivateUpgradeObservation
	startErr := WithExistingBootstrapLockContext(t.Context(), pin.Root(), func(ctx context.Context) error {
		if _, err := BeginCoordinatedUpgradeWithLock(ctx, pin, op, ordinary); !errors.Is(err, upgradestate.ErrPrivateUpgradeOperation) {
			t.Fatalf("unverified begin: %v", err)
		}
		var beginErr error
		accepted, beginErr = BeginCoordinatedUpgradeWithLock(ctx, pin, op, verified)
		if beginErr != nil || accepted.OperationID != op || !accepted.Coordinated || accepted.Phase != upgradestate.UpgradeDraining {
			t.Fatalf("coordinated begin: %+v %v", accepted, beginErr)
		}
		if retry, err := BeginCoordinatedUpgradeWithLock(ctx, pin, op, verified); err != nil || retry != accepted {
			t.Fatalf("begin replay: %+v %v", retry, err)
		}
		assertUnverifiedCoordinatorRefused(t, ctx, pin, op, ordinary)

		return nil
	})
	if startErr != nil {
		t.Fatal(startErr)
	}
	return accepted
}

func assertAuthorizationRequiresCoordinator(t *testing.T, ctx context.Context, pin taskdir.RootPin, verified, ordinary Options) {
	t.Helper()
	op := verified.CoordinatedUpgrade
	if _, err := AuthorizePrivateUpgradeCompletionWithLock(ctx, pin, op, ordinary); !errors.Is(err, upgradestate.ErrPrivateUpgradeOperation) {
		t.Fatalf("unverified authorization: %v", err)
	}
	if got, err := AuthorizePrivateUpgradeCompletionWithLock(ctx, pin, op, verified); err != nil || got.Phase != upgradestate.UpgradeAuthorized || !got.Coordinated {
		t.Fatalf("coordinated authorization: %+v %v", got, err)
	}
	if _, _, err := CompletePrivateUpgradeWithLock(ctx, pin, op, nil, ordinary); !errors.Is(err, upgradestate.ErrPrivateUpgradeOperation) {
		t.Fatalf("unverified completion: %v", err)
	}
}
