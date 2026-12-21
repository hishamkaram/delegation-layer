package ownerrefresh_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/acceptedtarget"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/stoppeer"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/upgradejournal"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/ownerrefresh"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/preparationprobe"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/ownerstatus"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	ownershutdown "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/shutdown"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	supervisorfixturepair "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/pair"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestUpgradeCompletionRefreshDoesNotContactAcceptedTargetOwner(t *testing.T) {
	exerciseUpgradeRefreshAcceptedTarget(t, true)
}

func TestUpgradeCurrentRefreshDoesNotContactAcceptedTargetOwner(t *testing.T) {
	exerciseUpgradeRefreshAcceptedTarget(t, false)
}

func exerciseUpgradeRefreshAcceptedTarget(t *testing.T, complete bool) {
	t.Helper()
	store, original, owner := preparationprobe.New(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	selected, contacts := stoppeer.New(t, ctx, store, pin, original.Binding())
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	// Before accepting any target, prove that this exact live peer is reachable
	// and authenticated. Busy is fixture behavior, never native closure proof.
	baseline, baselineErr := ownershutdown.StopOwnerServingAt(ctx, reader, selected)
	if baselineErr != nil || baseline.State != ownerstatus.OwnerStopBusy || contacts.Load() != 1 {
		t.Fatalf("stop-boundary fixture was not reachable: %+v contacts=%d err=%v", baseline, contacts.Load(), baselineErr)
	}
	contacts.Store(0)
	target, birth, done := acceptedtarget.Start(t, owner, original.Binding())
	operation := upgradejournal.Accepted(t, pin, original.Binding(), target, birth)
	before := supervisorfixturepair.CapturePairFaultWitness(t, filepath.Dir(original.Binding().ConfigPath))
	var exact infraupgrade.UpgradeOperationID
	if complete {
		exact = infraupgrade.UpgradeOperationID(operation)
	}
	observed, released, terminal, releaseErr := ownerrefresh.Release(ctx, reader, pin, exact, selected, ownerrefresh.Explicit)
	if !terminal || released {
		t.Errorf("accepted target refresh was not a terminal retirement refusal: terminal=%t released=%t", terminal, released)
	}
	assertUpgradeAcceptedTargetRefusal(t, observed, releaseErr, operation)
	if contacts.Load() != 0 {
		t.Errorf("accepted target's selected owner received forbidden retirement contact: contacts=%d phase=%s completed=%t terminal=%t err=%v", contacts.Load(), observed.Phase, observed.Completed, terminal, releaseErr)
	}
	select {
	case <-done:
		t.Error("refresh ended the actual target before its cooperative input was closed")
	default:
	}
	supervisorfixturepair.AssertPairFaultWitness(t, filepath.Dir(original.Binding().ConfigPath), before)
}

func assertUpgradeAcceptedTargetRefusal(t *testing.T, observed upgradestate.PrivateUpgradeObservation, releaseErr error, operation upgradestate.UpgradeOperationID) {
	t.Helper()
	var pending *upgradestate.PrivateUpgradeError
	if !errors.Is(releaseErr, upgradestate.ErrPrivateUpgradePending) || !errors.As(releaseErr, &pending) || pending.ReasonCode != ownerrefresh.SuccessorStartAccepted || observed.OperationID != operation || observed.Completed {
		t.Errorf("accepted target refresh lost its exact refusal: observed=%+v err=%v", observed, releaseErr)
	}
}

func TestUpgradeRefreshBeforeAcceptedStartCanContactOwner(t *testing.T) {
	for _, state := range []string{"no operation", "current before Start", "exact before Start"} {
		t.Run(state, func(t *testing.T) {
			exerciseUpgradeRefreshBeforeStart(t, state)
		})
	}
}

func exerciseUpgradeRefreshBeforeStart(t *testing.T, state string) {
	t.Helper()
	store, original, _ := preparationprobe.New(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	selected, contacts := stoppeer.New(t, ctx, store, pin, original.Binding())
	var operation infraupgrade.UpgradeOperationID
	if state != "no operation" {
		current := upgradejournal.Pending(t, pin, original.Binding(), upgradejournal.Predecessor(t, original.Binding()))
		if state == "exact before Start" {
			operation = infraupgrade.UpgradeOperationID(current)
		}
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	_, released, terminal, err := ownerrefresh.Release(ctx, reader, pin, operation, selected, ownerrefresh.Explicit)
	if terminal || released || !errors.Is(err, infraprotocol.ErrOwnerBusy) || contacts.Load() != 1 {
		t.Fatalf("pre-Start refresh was incorrectly fenced: terminal=%t released=%t contacts=%d err=%v", terminal, released, contacts.Load(), err)
	}
}
