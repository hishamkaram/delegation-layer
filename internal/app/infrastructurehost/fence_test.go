package infrastructurehost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/stoppeer"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/upgradejournal"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/ownerrefresh"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/preparationprobe"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	supervisorfixturepair "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/pair"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestExactCompletionAdvancesOnlyItsDrainAndPreservesMode(t *testing.T) {
	for _, tc := range []struct {
		name          string
		mode          upgradestate.UpgradeMode
		advanceBefore bool
	}{
		{"reactive draining", upgradestate.UpgradeReactive, false},
		{"proactive draining", upgradestate.UpgradeOperationRequired, false},
		{"proactive awaiting installation", upgradestate.UpgradeOperationRequired, true},
	} {
		t.Run(tc.name, func(t *testing.T) { exerciseExactCompletionAuthorization(t, tc.mode, tc.advanceBefore) })
	}
}

func exerciseExactCompletionAuthorization(t *testing.T, mode upgradestate.UpgradeMode, advanceBefore bool) {
	t.Helper()
	store, original, owner := preparationprobe.New(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	authorizations := 0
	options := pueue.Options{
		ObservationTimeout: 10 * time.Second, WaitForPendingClose: true, PrivateGenerationGuard: owner, DaemonWaitOwner: owner, DaemonStartGuard: owner,
		PrivateMigrationAuthorizer: func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) error {
			authorizations++
			return nil
		},
	}
	preparation := infrastructurePreparationOwner{store: store, options: options, lookup: installation.ExecutableLookup{InitialExecutable: filepath.Join(owner.Base(), "missing-pueue")}}
	var operation upgradestate.UpgradeOperationID
	base := filepath.Dir(original.Binding().ConfigPath)
	before := supervisorfixturepair.CapturePairFaultWitness(t, base)
	err = pueue.WithExistingBootstrapLockContext(ctx, store.Root, func(locked context.Context) error {
		var beginErr error
		operation, beginErr = beginExactCompletionFixture(locked, pin, mode, advanceBefore, options)
		if beginErr != nil {
			return beginErr
		}
		observed, completeErr := preparation.upgradeLocked(locked, pin, infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeComplete, OperationID: infraupgrade.UpgradeOperationID(operation)})
		if completeErr == nil || observed.OperationID != operation || observed.Phase != upgradestate.UpgradeAuthorized {
			t.Errorf("completion did not authorize its exact drain before missing target refusal: %+v %v", observed, completeErr)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	observed, found, err := upgradeview.Observe(ctx, pin, operation)
	if err != nil || !found || observed.Mode != mode || observed.Phase != upgradestate.UpgradeAuthorized || authorizations != 1 {
		t.Fatalf("exact completion changed mode or skipped drain policy: %+v found=%t calls=%d err=%v", observed, found, authorizations, err)
	}
	assertExactCompletionAuthorization(t, base, mode, operation)
	after := supervisorfixturepair.CapturePairFaultWitness(t, base)
	// Only the exact drain/authorization record may change before the
	// unavailable target is refused. Pair, migration and Start stay fixed.
	delete(before, "bootstrap.pending")
	delete(after, "bootstrap.pending")
	if !maps.Equal(before, after) {
		t.Fatal("authorization changed pair, migration or Start evidence")
	}
}

func beginExactCompletionFixture(ctx context.Context, pin taskdir.RootPin, mode upgradestate.UpgradeMode, advanceBefore bool, options pueue.Options) (upgradestate.UpgradeOperationID, error) {
	begun, err := pueue.BeginPrivateUpgradeWithLock(ctx, pin, mode, options)
	if err != nil || !advanceBefore {
		return begun.OperationID, err
	}
	awaiting, err := pueue.AdvancePrivateUpgradeDrainWithLock(ctx, pin, begun.OperationID, options)
	if err == nil && awaiting.Phase != upgradestate.UpgradeAwaitingInstallation {
		err = errors.New("fixture did not reach awaiting installation")
	}
	return begun.OperationID, err
}

func assertExactCompletionAuthorization(t *testing.T, base string, mode upgradestate.UpgradeMode, operation upgradestate.UpgradeOperationID) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(base, "bootstrap.pending"))
	if err != nil {
		t.Fatal(err)
	}
	var record struct {
		Drain struct {
			Authorization *struct {
				OperationID upgradestate.UpgradeOperationID `json:"operation_id"`
			} `json:"completion_authorization"`
		} `json:"drain_v1"`
	}
	if err = json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	if mode == upgradestate.UpgradeOperationRequired && (record.Drain.Authorization == nil || record.Drain.Authorization.OperationID != operation) {
		t.Fatal("proactive completion lost its explicit authorization")
	}
	if mode == upgradestate.UpgradeReactive && record.Drain.Authorization != nil {
		t.Fatal("reactive completion invented proactive authority")
	}
}

func TestCompletedExactUpgradeReplaysBeforeCurrentDrainAndRefresh(t *testing.T) {
	store, original, owner := preparationprobe.New(t)
	pin, a, b := upgradejournal.CompletedAndDraining(t, store, original.Binding())
	// Completed A must replay without consulting even unreadable migration
	// evidence belonging to the later current B.
	testfile.Write(t, filepath.Join(store.Root, ".supervisor", "migration.json"), []byte("unreadable current B migration"))
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	before := supervisorfixturepair.CapturePairFaultWitness(t, filepath.Dir(original.Binding().ConfigPath))
	preparation := infrastructurePreparationOwner{store: store, options: pueue.Options{PrivateGenerationGuard: owner, DaemonStartGuard: owner, DaemonWaitOwner: owner}}
	err = pueue.WithExistingBootstrapLockContext(ctx, store.Root, func(locked context.Context) error {
		observed, transitionErr := preparation.upgradeLocked(locked, pin, infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeComplete, OperationID: a})
		if transitionErr != nil || !observed.Completed || observed.OperationID != upgradestate.UpgradeOperationID(a) {
			t.Errorf("retained completion advanced current drain: %+v %v", observed, transitionErr)
		}
		return transitionErr
	})
	if err != nil {
		t.Fatal(err)
	}
	// A stale selected owner must never even be contacted after completed A.
	stale := infrastartup.StartupReference{Sequence: 19, Epoch: strings.Repeat("c", 32), IntentSHA256: strings.Repeat("d", 64)}
	contact := infrastructurePreparationContact{resources: &infrastructureRoutingResources{reader: reader, target: store}, selection: infrastructureRoutingSelection{owner: stale}}
	outcome, err := contact.requestUpgrade(ctx, pin, infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeComplete, OperationID: a}, ownerrefresh.Explicit)
	if err != nil || outcome.Condition != infraupgrade.UpgradeOK || !outcome.Report.Completed || outcome.Report.OperationID != a {
		t.Fatalf("completed A attempted owner refresh: %+v err=%v", outcome, err)
	}
	current, found, err := upgradeview.Observe(ctx, pin, upgradestate.UpgradeOperationID(b))
	if err != nil || !found || current.Phase != upgradestate.UpgradeDraining {
		t.Fatalf("B changed: %+v %t %v", current, found, err)
	}
	supervisorfixturepair.AssertPairFaultWitness(t, filepath.Dir(original.Binding().ConfigPath), before)
}

// The canonical accepted-start records are fixture data, independently checked
// by production readers. The finite target below has an actual joined cmd.Wait.
// The authenticated Unix peer replies Busy so a forbidden retirement CONTACT
// fails without retiring a real resident or stranding a native daemon.
func TestUpgradeRefreshCanonicalFaultDoesNotContactOrBecomeBusy(t *testing.T) {
	for _, complete := range []bool{false, true} {
		t.Run(fmt.Sprintf("complete=%t", complete), func(t *testing.T) {
			store, original, _ := preparationprobe.New(t)
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			pin, err := store.PinRootContext(ctx)
			if err != nil {
				t.Fatal(err)
			}
			selected, contacts := stoppeer.New(t, ctx, store, pin, original.Binding())
			operation := upgradejournal.Pending(t, pin, original.Binding(), upgradejournal.Predecessor(t, original.Binding()))
			testfile.Write(t, filepath.Join(store.Root, ".supervisor", "migration.json"), []byte("corrupt canonical migration"))
			reader, err := taskdir.OpenReadOnlyStoreContext(ctx, store.Root, predicate.Default())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if closeErr := reader.Close(); closeErr != nil {
					t.Error(closeErr)
				}
			})
			request := infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeStatus}
			if complete {
				request.Action, request.OperationID = infraupgrade.UpgradeComplete, infraupgrade.UpgradeOperationID(operation)
			}
			before := supervisorfixturepair.CapturePairFaultWitness(t, filepath.Dir(original.Binding().ConfigPath))
			contact := infrastructurePreparationContact{resources: &infrastructureRoutingResources{reader: reader, target: store}, selection: infrastructureRoutingSelection{owner: selected}}
			outcome, err := contact.requestUpgrade(ctx, pin, request, ownerrefresh.Explicit)
			if err == nil || outcome.Condition != infraupgrade.UpgradeFault || outcome.ReasonCode == "owner_refresh_busy" || outcome.Report.OperationID != infraupgrade.UpgradeOperationID(operation) || contacts.Load() != 0 {
				t.Fatalf("canonical read fault reached retirement or lost operation: outcome=%+v contacts=%d err=%v", outcome, contacts.Load(), err)
			}
			supervisorfixturepair.AssertPairFaultWitness(t, filepath.Dir(original.Binding().ConfigPath), before)
		})
	}
}
