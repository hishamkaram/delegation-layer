package infrastructurehost

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/inspectionpeer"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/upgradejournal"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/hostfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/ownerrefresh"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/preparationprobe"

	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradediagnostic"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// The exact boundary after the outer observation is deterministic: A has now
// completed, but its inspection edge remains stale. Historical records are
// DATA; the real rooted store/EX and authenticated request client are exercised.
func TestUpgradeReadyCurrentContactsCustodianWithoutRetirement(t *testing.T) {
	store, client, _ := preparationprobe.New(t)
	pin, operation := upgradejournal.CompletedInspection(t, store, client.Binding())
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	startup, reference, stops, contacts := inspectionpeer.New(t, ctx, store, pin, operation, infraupgrade.UpgradeReadyCurrent)
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	observed, released, terminal, err := ownerrefresh.Release(ctx, reader, pin, operation, startup, ownerrefresh.Explicit)
	if err != nil || !terminal || released || !observed.Completed || observed.OperationID != upgradestate.UpgradeOperationID(operation) || stops.Load() != 0 {
		t.Fatalf("completed derived cleanup retired custodian: terminal=%t completed=%t stops=%d err=%v", terminal, observed.Completed, stops.Load(), err)
	}
	contact := infrastructurePreparationContact{resources: &infrastructureRoutingResources{reader: reader, target: store}, selection: infrastructureRoutingSelection{owner: startup}}
	// Even a caller requesting refresh cannot retire an owner before ReadyCurrent fences A.
	outcome, err := contact.requestUpgrade(ctx, pin, infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeReadyCurrent, OperationID: operation, Context: reference}, ownerrefresh.Explicit)
	if err != nil || outcome.Condition != infraupgrade.UpgradePending || !outcome.Report.Completed || outcome.Report.OperationID != operation || contacts.Load() != 1 || stops.Load() != 0 {
		t.Fatalf("completed cleanup did not contact current owner: outcome=%+v contacts=%d stops=%d err=%v", outcome, contacts.Load(), stops.Load(), err)
	}
}

// The authored daemon is finite and joined. Removing its fixture readiness
// marker models an unavailable endpoint, not closure of a real Pueue daemon.
func TestUpgradeInspectionOrdinaryEnsurePreservesExistingStartupAuthority(t *testing.T) {
	store, client, owner := preparationprobe.New(t)
	pin, _ := upgradejournal.CompletedInspection(t, store, client.Binding())
	base := filepath.Dir(client.Binding().ConfigPath)
	// The fixture listener is separately owned from its finite daemon role.
	// A live listener plus refused CLI status correctly means a hard refusal,
	// not daemon absence. Close and join that exact owner before withdrawing
	// readiness; its normal cleanup remains idempotent.
	owner.CloseListener(t)
	if err := os.Remove(filepath.Join(base, "ready")); err != nil {
		t.Fatal(err)
	}
	selected := infralaunch.LaunchContext{Protocol: infraprotocol.RecordProtocolVersion, Root: store.Root, RootID: store.RootID, OS: runtime.GOOS, SupervisorExecutable: client.Binding().ClientExecutable, ControlEnvironment: []string{}, MaintenanceEnvironment: []string{}}
	digest, err := selected.Digest()
	if err != nil {
		t.Fatal(err)
	}
	observation, err := infraobservation.NewPreparationObservation(owner, infralaunch.LaunchContextReference{SHA256: digest})
	if err != nil {
		t.Fatal(err)
	}
	var starts atomic.Int32
	options := pueue.Options{ObservationTimeout: 10 * time.Second, WaitForPendingClose: true, PrivateGenerationGuard: owner, DaemonWaitOwner: owner, DaemonStartGuard: hostfixture.Guard(func(ctx context.Context, root string, start func() error) error {
		starts.Add(1)
		return owner.GuardDaemonStart(ctx, root, start)
	})}
	preparation := infrastructurePreparationOwner{store: store, options: options, observation: observation, lookup: installation.ExecutableLookup{InitialExecutable: selected.SupervisorExecutable}}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	outcome, err := preparation.performUpgrade(ctx, pin, infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeEnsure}, selected)
	if err != nil || outcome.Condition != infraupgrade.UpgradeOK || outcome.Report != (infraupgrade.UpgradeReport{}) || starts.Load() != 1 {
		t.Fatalf("ordinary restart was replaced by endless no-Start pending: starts=%d outcome=%+v err=%v", starts.Load(), outcome, err)
	}
	present, matches, err := inspectiongroup.GroupHeadMatchesBinding(ctx, store, client.Binding())
	if err != nil || !present || !matches {
		t.Fatalf("ordinary startup did not finish derived readiness: %v", err)
	}
}

// At the recorded completion tail the serving owner started the successor and
// holds its sole Wait. An explicit refresh that gains no helper must keep that
// owner, so the same resident receives the completion and restart custody is
// never stranded in a released predecessor.
func TestUpgradeCompletionTailRefreshKeepsWaitHolder(t *testing.T) {
	store, client, _ := preparationprobe.New(t)
	pin, operation := upgradejournal.CompletionTail(t, store, client.Binding())
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	err := pueue.WithExistingBootstrapLockContext(ctx, store.Root, func(locked context.Context) error {
		observed, stage, stageErr := pueue.ObservePrivateUpgradeStartStageWithLock(locked, pin, upgradestate.UpgradeOperationID(operation))
		if stageErr != nil || stage != upgradediagnostic.CompletionRecorded || observed.Completed {
			t.Fatalf("fixture is not the production-validated completion tail: stage=%q observed=%+v err=%v", stage, observed, stageErr)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	startup, reference, stops, contacts := inspectionpeer.New(t, ctx, store, pin, operation, infraupgrade.UpgradeComplete)
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, store.Root, predicate.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := reader.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	_, released, terminal, err := ownerrefresh.Release(ctx, reader, pin, operation, startup, ownerrefresh.Explicit)
	if err != nil || released || terminal || stops.Load() != 0 {
		t.Fatalf("completion tail refresh retired the Wait holder: released=%t terminal=%t stops=%d err=%v", released, terminal, stops.Load(), err)
	}
	contact := infrastructurePreparationContact{resources: &infrastructureRoutingResources{reader: reader, target: store}, selection: infrastructureRoutingSelection{owner: startup}}
	outcome, err := contact.requestUpgrade(ctx, pin, infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeComplete, OperationID: operation, Context: reference}, ownerrefresh.Explicit)
	if err != nil || outcome.Report.OperationID != operation || contacts.Load() != 1 || stops.Load() != 0 {
		t.Fatalf("completion tail did not reach the same serving owner: outcome=%+v contacts=%d stops=%d err=%v", outcome, contacts.Load(), stops.Load(), err)
	}
}
