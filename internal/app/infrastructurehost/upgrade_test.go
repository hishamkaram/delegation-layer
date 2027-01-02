package infrastructurehost

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/installedpair"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/hostfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/preparationprobe"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/savedfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/upgradejournal"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/testsupport/waitmarker"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/invocationorigin"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	pueueenv "github.com/hishamkaram/delegation-layer/internal/pueue/controlenv"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradeview"
	infrabinding "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/binding"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	supervisorfixturepair "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/pair"
	supervisorfixturestore "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/store"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/entryrefusal"
)

func TestUpgradeOrdinaryCurrentEnsureDoesNotCreateOperationOrStart(t *testing.T) {
	store, original, owner := preparationprobe.New(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	selected := infralaunch.LaunchContext{Protocol: infraprotocol.RecordProtocolVersion, Root: store.Root, RootID: store.RootID, OS: runtime.GOOS, SupervisorExecutable: original.Binding().ClientExecutable, ControlEnvironment: pueueenv.Default(), MaintenanceEnvironment: []string{}}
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
	if err = supervisorscheduling.EnsureAdmissionSchedulingContext(ctx, store.Root, original); err != nil {
		t.Fatal(err)
	}
	preparation := infrastructurePreparationOwner{store: store, options: options, observation: observation, lookup: installation.ExecutableLookup{InitialExecutable: selected.SupervisorExecutable}}
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	before := supervisorfixturepair.CapturePairFaultWitness(t, filepath.Dir(original.Binding().ConfigPath))
	for range 2 {
		outcome, prepareErr := preparation.performUpgrade(ctx, pin, infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeEnsure}, selected)
		if prepareErr != nil || outcome.Condition != infraupgrade.UpgradeOK || outcome.Report != (infraupgrade.UpgradeReport{}) {
			t.Fatalf("ordinary ensure became upgrade: %+v %v", outcome, prepareErr)
		}
	}
	if starts.Load() != 0 || observation.Disposition().Kind != infradisposition.DispositionWarmReuse {
		t.Fatalf("ordinary same-pair ensure started daemon: count=%d disposition=%+v", starts.Load(), observation.Disposition())
	}
	supervisorfixturepair.AssertPairFaultWitness(t, filepath.Dir(original.Binding().ConfigPath), before)
	if ordinary, observeErr := installedpair.Ordinary(t.Context(), pin, infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradePrepare}, selected); observeErr != nil || ordinary {
		t.Fatalf("proactive preparation selected ordinary path: %t %v", ordinary, observeErr)
	}
}

func TestUpgradeAbandonFencesLateCompletion(t *testing.T) {
	store, original, owner := preparationprobe.New(t)
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	options := pueue.Options{ObservationTimeout: 10 * time.Second, WaitForPendingClose: true, PrivateGenerationGuard: owner, DaemonWaitOwner: owner, DaemonStartGuard: owner}
	var operation upgradestate.UpgradeOperationID
	if err = pueue.WithExistingBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
		observed, beginErr := pueue.BeginPrivateUpgradeWithLock(ctx, pin, upgradestate.UpgradeOperationRequired, options)
		operation = observed.OperationID
		return beginErr
	}); err != nil {
		t.Fatal(err)
	}
	selected := infralaunch.LaunchContext{SupervisorExecutable: original.Binding().ClientExecutable}
	preparation := infrastructurePreparationOwner{store: store, options: options}
	request := infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeAbandon, OperationID: infraupgrade.UpgradeOperationID(operation)}
	for range 2 {
		outcome, checkErr := preparation.performUpgrade(t.Context(), pin, request, selected)
		if checkErr != nil || outcome.Condition != infraupgrade.UpgradeOK || !outcome.Report.Abandoned || outcome.Report.Completed || outcome.Report.OperationID != request.OperationID {
			t.Fatalf("release: %+v %v", outcome, checkErr)
		}
	}
	if ordinary, checkErr := installedpair.Ordinary(t.Context(), pin, infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeEnsure}, selected); checkErr != nil || !ordinary {
		t.Fatalf("same installation still blocked: %v", checkErr)
	}
	routing := Routing{invocation: CaptureInvocation(t.Context()), defaultRunner: "/must-not-open/delegate-run"}
	request.Action = infraupgrade.UpgradeComplete
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	outcome, err := routing.UpgradeOwn(ctx, store, selected, request, false)
	if err != nil || outcome.Condition != infraupgrade.UpgradeRefused {
		t.Fatalf("late completion: %+v %v", outcome, err)
	}
}

// Status lets a caller repeat an unfinished withdrawal beside an entry that
// stops every other supervisor command. The repeat must then really finish.
func TestUpgradeAbandonResumesBesideAnUnexpectedEntry(t *testing.T) {
	store, original, owner := preparationprobe.New(t)
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	options := pueue.Options{ObservationTimeout: 10 * time.Second, WaitForPendingClose: true, PrivateGenerationGuard: owner, DaemonWaitOwner: owner, DaemonStartGuard: owner}
	var operation upgradestate.UpgradeOperationID
	if err = pueue.WithExistingBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
		observed, beginErr := pueue.BeginPrivateUpgradeWithLock(ctx, pin, upgradestate.UpgradeOperationRequired, options)
		operation = observed.OperationID
		return beginErr
	}); err != nil {
		t.Fatal(err)
	}
	// The record that an interrupted withdrawal leaves behind.
	path := filepath.Join(store.Root, ".supervisor", "bootstrap.pending")
	data := testfile.Read(t, path)
	if err = os.WriteFile(path, bytes.Replace(data, []byte(`"phase":"draining"`), []byte(`"phase":"abandoning"`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	if active, found, observeErr := upgradeview.Observe(t.Context(), pin, operation); observeErr != nil || !found || active.Phase != upgradestate.UpgradeAbandoning {
		t.Fatalf("interrupted withdrawal = %+v, %t, %v", active, found, observeErr)
	}
	if err = os.MkdirAll(filepath.Join(store.Root, "workspaces", "odd"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err = store.CheckListingsContext(t.Context()); entryrefusal.Of(err) == nil {
		t.Fatalf("the entry does not stop a listing: %v", err)
	}
	preparation := infrastructurePreparationOwner{store: store, options: options}
	request := infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeAbandon, OperationID: infraupgrade.UpgradeOperationID(operation)}
	outcome, err := preparation.performUpgrade(t.Context(), pin, request, infralaunch.LaunchContext{SupervisorExecutable: original.Binding().ClientExecutable})
	if err != nil || outcome.Condition != infraupgrade.UpgradeOK || !outcome.Report.Abandoned || outcome.Report.OperationID != request.OperationID {
		t.Fatalf("repeat beside the entry: %+v %v", outcome, err)
	}
}

func TestUpgradeRoutingWrongCompleteIsPassiveBeforeRunnerAndStaging(t *testing.T) {
	f := savedfixture.New(t, infrabinding.SavedBindingTaskMetadata, true)
	pin, err := f.Store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(f.Store.Root, ".supervisor")
	if err = os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	op := infraupgrade.UpgradeOperationID("upgrade-v1:" + strings.Repeat("9", 32))
	data, err := controlrecord.MarshalCanonical(map[string]any{"schema_version": task.SchemaVersion, "drain_v1": map[string]any{"root": map[string]any{"path": pin.Root(), "id": pin.RootID(), "device": pin.Device(), "inode": pin.Inode()}, "predecessor": f.Binding, "operation_id": op, "mode": "operation_required", "phase": "draining"}})
	if err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, filepath.Join(base, "bootstrap.pending"), data)
	invocationorigin.Unset(t)
	routing := Routing{invocation: CaptureInvocation(t.Context()), defaultRunner: "/must-not-open/delegate-run"}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	before := supervisorfixturestore.SnapshotStore(t, f.Store.Root)
	wrong := infraupgrade.UpgradeOperationID("upgrade-v1:" + strings.Repeat("8", 32))
	for _, action := range []infraupgrade.UpgradeAction{infraupgrade.UpgradeAbandon, infraupgrade.UpgradeComplete} {
		outcome, err := routing.UpgradeOwn(ctx, f.Store, infralaunch.LaunchContext{}, infraupgrade.UpgradeRequest{Action: action, OperationID: wrong}, true)
		if err != nil || outcome.Condition != infraupgrade.UpgradeRefused || outcome.Report != (infraupgrade.UpgradeReport{}) {
			t.Fatalf("wrong OP reached preparation: %+v %v", outcome, err)
		}
	}
	if !maps.Equal(before, supervisorfixturestore.SnapshotStore(t, f.Store.Root)) {
		t.Fatal("wrong completion staged or changed root state")
	}
}

// The settlement-port double supplies only test inputs. This store workflow
// test proves fencing/error projection, not native custody or Wait completion.
type upgradeWaitPendingPort struct {
	pueue.DaemonWaitOwner
	root     string
	expected processidentity.ProcessRef
	owned    bool
	cause    error
	calls    atomic.Int32
}

func (w *upgradeWaitPendingPort) ObserveDaemonWait(ctx context.Context, root string, expected processidentity.ProcessRef) (bool, bool, error) {
	if err := ctx.Err(); err != nil {
		return false, false, err
	}
	same, err := processidentity.SameProcess(expected, w.expected)
	if err != nil || !same || root != w.root {
		return false, false, errors.Join(infraorigin.ErrIdentity, err)
	}
	w.calls.Add(1)
	return w.owned, false, w.cause
}

func TestUpgradeWaitPendingThroughCanonicalStoreWorkflow(t *testing.T) {
	for _, test := range []struct {
		name      string
		owned     bool
		cause     error
		condition infraupgrade.UpgradeCondition
	}{
		{"private registered wait pending", true, nil, infraupgrade.UpgradePending},
		{"tagged historical custodian pending", false, &waitmarker.HistoricalError{Cause: infraprotocol.ErrOwnerPending}, infraupgrade.UpgradePending},
		{"unbranded owner marker remains fault", false, infraprotocol.ErrOwnerPending, infraupgrade.UpgradeFault},
	} {
		t.Run(test.name, func(t *testing.T) {
			testUpgradeWaitPendingStoreWorkflow(t, test.owned, test.cause, test.condition)
		})
	}
}

func testUpgradeWaitPendingStoreWorkflow(t *testing.T, owned bool, waitErr error, condition infraupgrade.UpgradeCondition) {
	t.Helper()
	store, original, owner := preparationprobe.New(t)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	pin, err := store.PinRootContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	binding := original.Binding()
	predecessor := upgradejournal.Predecessor(t, binding)
	wait := &upgradeWaitPendingPort{DaemonWaitOwner: owner, root: store.Root, expected: predecessor, owned: owned, cause: waitErr}
	selected := infralaunch.LaunchContext{Protocol: infraprotocol.RecordProtocolVersion, Root: store.Root, RootID: store.RootID, OS: runtime.GOOS, SupervisorExecutable: binding.ClientExecutable, ControlEnvironment: pueueenv.Default(), MaintenanceEnvironment: []string{}}
	observation, starts := newUpgradeWaitPendingObservation(t, selected)
	options := pueue.Options{ObservationTimeout: 10 * time.Second, WaitForPendingClose: true, PrivateGenerationGuard: owner, DaemonWaitOwner: wait, DaemonStartGuard: observation}
	op := upgradejournal.Pending(t, pin, binding, predecessor)
	base := filepath.Dir(binding.ConfigPath)
	before := supervisorfixturepair.CapturePairFaultWitness(t, base)
	preparation := infrastructurePreparationOwner{store: store, options: options, observation: observation, lookup: installation.ExecutableLookup{InitialExecutable: binding.ClientExecutable}}
	outcome, prepareErr := preparation.performUpgrade(ctx, pin, infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeComplete, OperationID: infraupgrade.UpgradeOperationID(op)}, selected)
	if outcome.Condition != condition || outcome.Report.OperationID != infraupgrade.UpgradeOperationID(op) || outcome.Report.Phase != infraupgrade.UpgradeMigrating || outcome.Report.Completed {
		t.Fatalf("canonical Wait workflow lost pending subject: outcome=%+v err=%v", outcome, prepareErr)
	}
	if condition == infraupgrade.UpgradePending && prepareErr != nil || condition == infraupgrade.UpgradeFault && !errors.Is(prepareErr, waitErr) {
		t.Fatalf("canonical Wait workflow error projection: condition=%s err=%v", outcome.Condition, prepareErr)
	}
	if wait.calls.Load() == 0 || starts.Load() != 0 || observation.Disposition() != (infradisposition.Disposition{}) {
		t.Fatalf("unresolved Wait gained readiness/Start: waits=%d starts=%d disposition=%+v", wait.calls.Load(), starts.Load(), observation.Disposition())
	}
	supervisorfixturepair.AssertPairFaultWitness(t, base, before)
}

func newUpgradeWaitPendingObservation(t *testing.T, selected infralaunch.LaunchContext) (*infraobservation.PreparationObservation, *atomic.Int32) {
	t.Helper()
	digest, err := selected.Digest()
	if err != nil {
		t.Fatal(err)
	}
	starts := new(atomic.Int32)
	guard := hostfixture.Guard(func(context.Context, string, func() error) error {
		starts.Add(1)
		return pueue.ErrInfrastructureOwnerRequired
	})
	observation, err := infraobservation.NewPreparationObservation(guard, infralaunch.LaunchContextReference{SHA256: digest})
	if err != nil {
		t.Fatal(err)
	}
	return observation, starts
}
