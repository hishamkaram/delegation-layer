package app

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/probefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/nativecallbacks"
	"github.com/hishamkaram/delegation-layer/internal/app/migrationtarget"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisormigration"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/callbackfault"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/callbackrecovery"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/groupmigration"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalgroup"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicallifetime"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalpair"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicaltask"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/installedpair"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/migrationreadiness"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/restartintent"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/retargeting"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/runnerqueue"
	statusfixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskimage"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	pueueenv "github.com/hishamkaram/delegation-layer/internal/pueue/controlenv"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	supervisorgroup "github.com/hishamkaram/delegation-layer/internal/supervisor/group"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturepair "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/pair"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	tasktaskmeta "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func TestMigrationPreparesInstalledPair(t *testing.T) {
	owner := componentfixture.New(t, componentfixture.Finite)
	store, err := taskdir.InitStore(owner.Root())
	owner.OwnStore(t, store)
	if err != nil {
		t.Fatal(err)
	}
	bundle := supervisorfixturepaths.CanonicalTempDir(t)
	clientPath, daemonPath := filepath.Join(bundle, "pueue"), filepath.Join(bundle, "pueued")
	execfixture.WriteExecutable(t, clientPath, "#!/bin/sh\nprintf 'pueue 4.0.4\\n'\n")
	execfixture.WriteExecutable(t, daemonPath, "#!/bin/sh\nexit 0\n")
	var prepared *pueue.Client
	err = pueue.WithBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
		var prepareErr error
		prepared, prepareErr = migrationtarget.PrepareCurrentWithLock(ctx, store.Root, (Dependencies{ResourceChecker: resourcecheck.Clear(), InitialSupervisorExecutable: clientPath}).supervisorLookup(), owner.SetupOptions(pueue.Options{}))
		return prepareErr
	})
	probefixture.SettleSupervisorProbeTestClient(t, prepared, err)
	if err != nil {
		t.Fatal(err)
	}
	binding := prepared.Binding()
	installedpair.Require(t, binding, clientPath, daemonPath)
}

func TestSupervisorMigrationRefusalGuidesSameRootStatusOnlyForPendingTransition(t *testing.T) {
	const inspect = "delegate supervisor status --json"
	const sensitive = "/private/user/config"
	cause := errors.Join(queueprotocol.ErrBinding, errors.New(sensitive))
	for _, test := range []struct {
		reason       string
		wantGuidance bool
	}{
		{reason: "transition_pending", wantGuidance: true},
		{reason: "state_unreadable"},
	} {
		t.Run(test.reason, func(t *testing.T) {
			failure := &recoveryfault.PrivateRecoveryError{ReasonCode: test.reason, Err: cause}
			result := commandOutcome(supervisormigration.Failure(supervisorview.New("migrate"), failure))
			control := result.response.SupervisorControl
			if result.code != 1 || control.ReasonCode != test.reason || control.NextAction != "stop_and_report" || control.Upgrade != nil {
				t.Fatalf("migration refusal changed action or invented an operation: code=%d control=%+v", result.code, control)
			}
			if !errors.Is(result.err, failure) || strings.Contains(result.err.Error(), sensitive) {
				t.Fatalf("migration refusal lost its cause or revealed a private path: %v", result.err)
			}
			message := result.err.Error()
			if strings.Contains(message, inspect) != test.wantGuidance ||
				strings.Contains(message, "same root arguments") != test.wantGuidance ||
				strings.Contains(message, "If it reports an installation upgrade") != test.wantGuidance ||
				strings.Contains(message, "keep its operation ID") != test.wantGuidance {
				t.Fatalf("migration refusal guidance = %q, want pending inspection guidance = %t", message, test.wantGuidance)
			}
		})
	}
}

func TestHealthyPublishedPairIgnoresUnusedRetainedInventory(t *testing.T) {
	store, deps, current := newSupervisorProbeTestFixture(t)
	if err := os.WriteFile(filepath.Join(store.Root, ".supervisor", "pueue-pair.json"), []byte("retired inventory"), 0o600); err != nil {
		t.Fatal(err)
	}
	var err error
	var admitted *pueue.Client
	err = pueue.WithBootstrapLockContext(t.Context(), store.Root, func(ctx context.Context) error {
		var prepareErr error
		admitted, prepareErr = supervisorprivateadmission.PreparePrivateAdmissionTransition(ctx, deps.supervisorLookup(), store, deps.SupervisorOptions)
		return prepareErr
	})
	probefixture.SettleSupervisorProbeTestClient(t, admitted, err)
	if err != nil || admitted.Binding() != current.Binding() {
		t.Fatalf("healthy published generation depended on unused inventory: %v", err)
	}
}

func TestRestartIntentDoesNotYieldToMissingPair(t *testing.T) {
	store, deps, current, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	original := current.Binding()
	restartintent.MissingTarget(t, original)
	base := filepath.Dir(original.ConfigPath)
	result := supervisorMigrate(store.Root, deps, statusfixture.MigrationResponse())
	if result.err == nil || result.response.SupervisorControl.ReasonCode != "predecessor_pair_unavailable" {
		t.Fatalf("missing target yielded restart ownership: %+v %v", result.response.SupervisorControl, result.err)
	}
	active, found, err := bindingrecord.Read(store.Root)
	if err != nil || !found || active != original {
		t.Fatalf("missing restart target changed active generation: %+v %v", active, err)
	}
	if _, err = os.Stat(filepath.Join(base, "migration.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("new migration started over restart intent: %v", err)
	}
}

func TestSupervisorMigrateReplacesRemovedPackagePair(t *testing.T) {
	t.Parallel()
	fixture := newHistoricalSupervisorFixturePaths(t)
	workspace, _ := prepareHistoricalSupervisorExecutables(t, fixture)
	fixture.options = historicalpair.Options()
	prepareHistoricalSupervisorTask(t, fixture, workspace)
	generationrecord.WriteGroup(t, fixture.store, fixture.predecessor)
	if err := os.WriteFile(fixture.statusPath, []byte(`{"tasks":{},"groups":{"default":{"status":"Running","parallel_tasks":0}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	metaBefore, err := os.ReadFile(filepath.Join(fixture.root, "tasks", fixture.req.TaskID, "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	historicalpair.Remove(t, fixture.clientA, fixture.daemonA)
	var successor *pueue.Client
	beforeWaits := len(fixture.component.DaemonWaits())
	err = pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		var prepareErr error
		successor, prepareErr = migrationtarget.PrepareCurrentWithLock(ctx, fixture.root, fixture.dependencies().supervisorLookup(), fixture.component.SetupOptions(fixture.options))
		fixture.component.OwnClient(successor, prepareErr)
		if prepareErr != nil {
			return prepareErr
		}
		if prepareErr = supervisorgeneration.RecoverInspectionGroupGenerationWithLock(ctx, fixture.store, successor, false); prepareErr != nil {
			return prepareErr
		}
		return supervisorgroup.MigrateInspectionSupervisorLocked(ctx, fixture.store, successor, pueue.DefaultObservationTimeout)
	})
	fixture.component.OwnDaemonClients(successor, beforeWaits)
	if successor != nil {
		fixture.current = successor
	}
	if err != nil {
		t.Fatal(err)
	}
	published, found, err := bindingrecord.Read(fixture.root)
	if err != nil || !found || published != successor.Binding() {
		t.Fatalf("explicit migration did not commit staged successor: %+v found=%t err=%v", published, found, err)
	}
	metaAfter, err := os.ReadFile(filepath.Join(fixture.root, "tasks", fixture.req.TaskID, "meta.json"))
	if err != nil || !bytes.Equal(metaBefore, metaAfter) {
		t.Fatalf("explicit migration changed historical metadata: %v", err)
	}
}

// An unmarked historical publication is immutable provenance, not permission
// to restart its missing installation. Explicit migration uses installed B and
// retains that provenance in history and task evidence.
func TestPublicSupervisorMigrateReplacesMissingHistoricalInstallation(t *testing.T) {
	t.Parallel()
	fixture := newHistoricalInstallationMigrationFixture(t, true)
	previous := fixture.component.DaemonWaits()
	if len(previous) != 1 {
		t.Fatalf("historical predecessor Wait count = %d, want one actual Start", len(previous))
	}
	before := taskimage.Capture(t, fixture.root, fixture.req.TaskID)
	deps := withSupervisorProbeRouting(t, fixture.dependencies(), fixture.component)
	result := supervisorMigrate(fixture.root, deps, statusfixture.MigrationResponse())
	if result.code != 0 || result.err != nil || result.response.SupervisorControl.State != "migrated" {
		t.Fatalf("public migration did not replace missing historical installation: code=%d control=%+v err=%v", result.code, result.response.SupervisorControl, result.err)
	}
	installedpair.RequireCompleted(t, fixture.transition(), fixture.clientB, fixture.daemonB, fixture.daemonStartLog, previous[0].PID())
	if after := taskimage.Capture(t, fixture.root, fixture.req.TaskID); !taskimage.Equal(before, after) {
		t.Fatal("public migration changed historical task bytes")
	}
	waitContext, cancelWait := supervisortimeout.ControlContextWithParent(t.Context(), fixture.options)
	defer cancelWait()
	if err := componentfixture.Await(waitContext, previous); err != nil {
		t.Fatal(err)
	}
}

func TestPublicSupervisorMigratePreservesMissingHistoricalConfig(t *testing.T) {
	fixture := newHistoricalInstallationMigrationFixture(t, true)
	previous := fixture.component.DaemonWaits()
	if len(previous) != 1 {
		t.Fatalf("historical predecessor Wait count = %d, want one actual Start", len(previous))
	}
	generationrecord.WriteGroup(t, fixture.store, fixture.predecessor)
	head := historicalgroup.Head(t, fixture.store)
	configPath := supervisorroot.ConfigPath(fixture.root)
	config := testfile.Read(t, configPath)
	// Restore the exact accepted config before the component's supported
	// shutdown and Wait cleanup, including when an assertion fails.
	t.Cleanup(func() {
		if err := os.WriteFile(configPath, config, 0o600); err != nil {
			t.Error(err)
		}
	})
	if err := os.Remove(configPath); err != nil {
		t.Fatal(err)
	}
	privateBefore := supervisorfixturepair.CapturePairFaultWitness(t, filepath.Dir(configPath))
	startsBefore := testfile.Read(t, fixture.daemonStartLog)
	taskBefore := taskimage.Capture(t, fixture.root, fixture.req.TaskID)
	deps := withSupervisorProbeRouting(t, fixture.dependencies(), fixture.component)
	result := supervisorMigrate(fixture.root, deps, statusfixture.MigrationResponse())
	if result.code == 0 || result.err == nil {
		t.Fatal("public migration accepted a missing historical config")
	}
	supervisorfixturepair.AssertPairFaultWitness(t, filepath.Dir(configPath), privateBefore)
	if _, err := os.Stat(configPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refused migration recreated historical config: %v", err)
	}
	if !bytes.Equal(startsBefore, testfile.Read(t, fixture.daemonStartLog)) {
		t.Fatal("missing config migration started a daemon")
	}
	if after := taskimage.Capture(t, fixture.root, fixture.req.TaskID); !taskimage.Equal(taskBefore, after) {
		t.Fatal("missing config migration changed historical task bytes")
	}
	historicalgroup.RequireUnchanged(t, fixture.store, head)
	select {
	case <-previous[0].Done():
		t.Fatal("missing config migration stopped the historical predecessor")
	default:
	}
}

func TestPublicSupervisorMigrateRefusesStoppedHistoricalGenerationBeforeIntent(t *testing.T) {
	t.Parallel()
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{false: "installation present", true: "installation missing"}[missing], func(t *testing.T) {
			runStoppedHistoricalMigrationRefusal(t, missing)
		})
	}
}

// Explicit migration owns completed private progress; a later inspection
// failure does not require rolling back an already-ready successor.
func TestPublicSupervisorMigrateRepairsStoppedMissingInstalledPair(t *testing.T) {
	fixture := newHistoricalSupervisorFixturePaths(t)
	workspace, _ := prepareHistoricalSupervisorExecutables(t, fixture)
	fixture.options = historicalpair.Options()
	prepareHistoricalSupervisorTask(t, fixture, workspace)
	installedpair.Require(t, fixture.predecessor, fixture.clientA, fixture.daemonA)
	generationrecord.WriteGroup(t, fixture.store, fixture.predecessor)
	head := historicalgroup.Head(t, fixture.store)
	fixture.pairFiles().Stop(t, fixture.component, fixture.options, fixture.predecessorClient)
	historicalpair.Remove(t, fixture.clientA, fixture.daemonA)
	testfile.Write(t, fixture.commandLog, nil)
	privateBefore := supervisorfixturepair.CapturePairFaultWitness(t, filepath.Dir(fixture.predecessor.ConfigPath))
	if privateBefore["bootstrap.pending"].Present || privateBefore["migration.json"].Present || privateBefore["migration-history.json"].Present {
		t.Fatal("stopped installed fixture already authorized a transition")
	}
	taskBefore := taskimage.Capture(t, fixture.root, fixture.req.TaskID)
	observerErrors := historicalqueue.ObserveGroup(t, fixture.statusPath, &fixture.options, head.Name)
	deps := fixture.dependencies()
	err := dispatchPairFault(t, "stopped missing installed pair", func(ctx context.Context) (*pueue.Client, error) {
		return supervisorprivateadmission.PreparePrivateAdmissionTransition(ctx, deps.supervisorLookup(), fixture.store, fixture.options)
	}, fixture.root)
	if !errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("stopped missing installed pair did not refuse dispatch admission: %v", err)
	}
	supervisorfixturepair.AssertPairFaultWitness(t, filepath.Dir(fixture.predecessor.ConfigPath), privateBefore)
	result := migratePairFault(t, "stopped missing installed pair", fixture.root, deps, fixture.component)
	control := result.response.SupervisorControl
	if result.code != 0 || result.err != nil || control.State != "migrated" || control.NextAction != "retry_dispatch" {
		t.Fatalf("public migration did not repair the stopped missing installation: code=%d control=%+v err=%v", result.code, control, result.err)
	}
	assertStoppedInstalledMigrationCompleted(t, fixture, head)
	select {
	case observerErr := <-observerErrors:
		t.Fatal(observerErr)
	default:
	}
	if after := taskimage.Capture(t, fixture.root, fixture.req.TaskID); !taskimage.Equal(taskBefore, after) {
		t.Fatal("explicit migration changed immutable admitted task evidence")
	}
	ctx, cancel := supervisortimeout.ControlContextWithParent(t.Context(), fixture.options)
	defer cancel()
	waits := fixture.component.DaemonWaits()
	if err = fixture.component.StopDaemons(ctx, waits); err != nil {
		t.Fatal(err)
	}
	if err = componentfixture.Await(ctx, waits); err != nil {
		t.Fatal(err)
	}
}

// Callback replacement changes logical supervisor identity. The private
// generation and inspection journal must agree on its successor while the
// original task store remains the owner of committed terminal evidence.
func TestPublicSupervisorMigrateReplacesLiveMissingPairAndCallback(t *testing.T) {
	fixture := newHistoricalSupervisorFixturePaths(t)
	head, observerErrors := prepareLiveCallbackMigration(t, fixture)
	taskBefore := taskimage.Capture(t, fixture.root, fixture.req.TaskID)
	deps := withSupervisorProbeRouting(t, fixture.dependencies(), fixture.component)
	result := supervisorMigrate(fixture.root, deps, statusfixture.MigrationResponse())
	control := result.response.SupervisorControl
	if result.code != 0 || result.err != nil || control.State != "migrated" || control.NextAction != "retry_dispatch" {
		t.Fatalf("public callback migration did not replace live missing installation: code=%d control=%+v err=%v", result.code, control, result.err)
	}
	assertLiveCallbackMigrationCompleted(t, fixture, head)
	if after := taskimage.Capture(t, fixture.root, fixture.req.TaskID); !taskimage.Equal(taskBefore, after) {
		t.Fatal("callback migration changed committed task evidence")
	}
	fixture.evidence().Require(t, fixture.td)
	callbackrecovery.Finish(t, fixture.component, fixture.options, observerErrors)
}

func TestPublicSupervisorMigrateReplacesStoppedMissingPairAndCallback(t *testing.T) {
	for _, withGroup := range []bool{true, false} {
		name := "without inspection head"
		if withGroup {
			name = "with inspection head"
		}
		t.Run(name, func(t *testing.T) { runStoppedCallbackMigration(t, withGroup) })
	}
}

func runStoppedCallbackMigration(t *testing.T, withGroup bool) {
	t.Helper()
	fixture, head, observerErrors := prepareStoppedCallbackMigration(t, withGroup)
	before := taskimage.Capture(t, fixture.root, fixture.req.TaskID)
	privateBefore := supervisorfixturepair.CapturePairFaultWitness(t, filepath.Dir(fixture.predecessor.ConfigPath))
	deps := fixture.dependencies()
	err := dispatchPairFault(t, "stopped callback installation", func(ctx context.Context) (*pueue.Client, error) {
		return supervisorprivateadmission.PreparePrivateAdmissionTransition(ctx, deps.supervisorLookup(), fixture.store, fixture.options)
	}, fixture.root)
	if !errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("ordinary admission did not refuse stopped missing installation: %v", err)
	}
	supervisorfixturepair.AssertPairFaultWitness(t, filepath.Dir(fixture.predecessor.ConfigPath), privateBefore)
	result := migratePairFault(t, "stopped callback installation", fixture.root, deps, fixture.component)
	control := result.response.SupervisorControl
	if result.code != 0 || result.err != nil || control.State != "migrated" || control.NextAction != "retry_dispatch" {
		t.Fatalf("public migration did not repair stopped missing callback installation: control=%+v err=%v", control, result.err)
	}
	if withGroup {
		assertLiveCallbackMigrationCompleted(t, fixture, head)
	} else {
		active, found, readErr := bindingrecord.Read(fixture.root)
		if readErr != nil || !found {
			t.Fatalf("read cold successor: found=%t err=%v", found, readErr)
		}
		fixture.successor = active
		installedpair.Require(t, active, fixture.clientB, fixture.daemonB)
		fixture.transition().RequireRecovered(t)
		callbackrecovery.RequireRetiredAlias(t, fixture.root)
	}
	if starts := string(testfile.Read(t, fixture.daemonStartLog)); starts != "A\nB\nB\n" {
		t.Fatalf("cold migration starts=%q, want initial A, recovered A via B, then B", starts)
	}
	if waits := len(fixture.component.DaemonWaits()); waits != 3 {
		t.Fatalf("cold migration actual Wait count=%d, want three", waits)
	}
	if after := taskimage.Capture(t, fixture.root, fixture.req.TaskID); !taskimage.Equal(before, after) {
		t.Fatal("cold callback migration changed original committed task bytes")
	}
	fixture.evidence().Require(t, fixture.td)
	callbackrecovery.Finish(t, fixture.component, fixture.options, observerErrors)
}

func prepareStoppedCallbackMigration(t *testing.T, withGroup bool) (*historicalSupervisorFixture, grouprecord.GroupRequestRecord, <-chan error) {
	t.Helper()
	fixture := newHistoricalSupervisorFixturePaths(t)
	prepareCommittedHistoricalCallbackTask(t, fixture)
	var head grouprecord.GroupRequestRecord
	if withGroup {
		generationrecord.WriteGroup(t, fixture.store, fixture.predecessor)
		head = historicalgroup.Head(t, fixture.store)
	}
	observerErrors := historicalqueue.ObserveGroup(t, fixture.statusPath, &fixture.options, head.Name)
	migrationreadiness.ConfirmEnded(t, fixture.store, fixture.td, fixture.evidence(), fixture.statusPath, fixture.predecessorClient)
	fixture.pairFiles().StopWithRestore(t, fixture.component, fixture.options, fixture.predecessorClient)
	callbackrecovery.SwitchInstallation(t, &fixture.options, fixture.clientB, fixture.clientA, fixture.daemonA)
	if err := os.Remove(fixture.runner); err != nil {
		t.Fatal(err)
	}
	return fixture, head, observerErrors
}

func TestPublicStoppedCallbackMigrationRefusesUnsafeRestore(t *testing.T) {
	for _, fault := range []string{"foreign active", "duplicate ended", "unresolved ended", "malformed managed ended"} {
		t.Run(fault, func(t *testing.T) {
			fixture, head, observerErrors := prepareStoppedCallbackMigration(t, true)
			callbackfault.UnsafeRestore(t, fixture.store, fault)
			taskBefore := taskimage.Capture(t, fixture.root, fixture.req.TaskID)
			privateBefore := supervisorfixturepair.CapturePairFaultWitness(t, filepath.Dir(fixture.predecessor.ConfigPath))
			result := migratePairFault(t, fault, fixture.root, fixture.dependencies(), fixture.component)
			control := result.response.SupervisorControl
			wantState := "unavailable"
			if fault == "foreign active" {
				// The validated running row is a positive busy observation. A
				// later unavailable diagnostic must retain that original report.
				wantState = "blocked"
				if control.ReasonCode != "active_work" {
					t.Fatalf("foreign running row lost its busy reason: %+v", control)
				}
			}
			if result.code == 0 || result.err == nil || control.State != wantState || control.NextAction != "stop_and_report" {
				t.Fatalf("unsafe cold restore did not refuse before recovery: control=%+v err=%v", control, result.err)
			}
			supervisorfixturepair.AssertPairFaultWitness(t, filepath.Dir(fixture.predecessor.ConfigPath), privateBefore)
			callbackrecovery.RequireNoIntent(t, fixture.root)
			callbackrecovery.RequireRetiredAlias(t, fixture.root)
			historicalgroup.RequireUnchanged(t, fixture.store, head)
			if starts := string(testfile.Read(t, fixture.daemonStartLog)); starts != "A\n" || len(fixture.component.DaemonWaits()) != 1 {
				t.Fatalf("unsafe raw restore started a recovery daemon: %q", starts)
			}
			if after := taskimage.Capture(t, fixture.root, fixture.req.TaskID); !taskimage.Equal(taskBefore, after) {
				t.Fatal("refused raw restore changed committed task bytes")
			}
			callbackrecovery.Finish(t, fixture.component, fixture.options, observerErrors)
		})
	}
}

func TestStoppedCallbackMigrationRetriesPreparationFault(t *testing.T) {
	for _, afterRename := range []bool{false, true} {
		name := "before config rename"
		if afterRename {
			name = "after config rename"
		}
		t.Run(name, func(t *testing.T) {
			fixture, head, observerErrors := prepareStoppedCallbackMigration(t, true)
			taskBefore := taskimage.Capture(t, fixture.root, fixture.req.TaskID)
			fixture.replacement().FailPreparation(t, fixture.component, fixture.options, afterRename)
			historicalgroup.RequireUnchanged(t, fixture.store, head)
			preparedConfig, err := os.Stat(fixture.predecessor.ConfigPath)
			if err != nil {
				t.Fatal(err)
			}
			preparedBytes := testfile.Read(t, fixture.predecessor.ConfigPath)
			result := migratePairFault(t, name+" public retry", fixture.root, fixture.dependencies(), fixture.component)
			control := result.response.SupervisorControl
			if result.code != 0 || result.err != nil || control.State != "migrated" || control.NextAction != "retry_dispatch" {
				t.Fatalf("stopped callback preparation fault stranded public retry: control=%+v err=%v", control, result.err)
			}
			assertLiveCallbackMigrationCompleted(t, fixture, head)
			if starts := string(testfile.Read(t, fixture.daemonStartLog)); starts != "A\nB\nB\nB\n" || len(fixture.component.DaemonWaits()) != 4 {
				t.Fatalf("fault retry did not preserve exactly four actual Starts/Waits: %q", starts)
			}
			if afterRename {
				callbackrecovery.RequireRetainedConfig(t, fixture.predecessor.ConfigPath, preparedConfig, preparedBytes)
			}
			if after := taskimage.Capture(t, fixture.root, fixture.req.TaskID); !taskimage.Equal(taskBefore, after) {
				t.Fatal("callback fault retry changed original committed task bytes")
			}
			fixture.evidence().Require(t, fixture.td)
			callbackrecovery.Finish(t, fixture.component, fixture.options, observerErrors)
		})
	}
}

func TestStoppedCallbackMigrationRefusesDifferentIdentityAlias(t *testing.T) {
	fixture := newHistoricalSupervisorFixturePaths(t)
	legacy, observerErrors := prepareLiveCallbackMigration(t, fixture)
	published := publishCallbackMigrationBeforeAliasCleanup(t, fixture, legacy)
	ctx, cancel := supervisortimeout.ControlContextWithParent(t.Context(), fixture.options)
	defer cancel()
	waits := fixture.component.DaemonWaits()
	if err := fixture.component.StopDaemons(ctx, waits); err != nil {
		t.Fatal(err)
	}
	if err := componentfixture.Await(ctx, waits); err != nil {
		t.Fatal(err)
	}
	status := testfile.Read(t, fixture.statusPath)
	clientC, _ := retargeting.Install(t, fixture.pairFiles(), fixture.store.RootID)
	if err := os.WriteFile(fixture.statusPath, status, 0o600); err != nil {
		t.Fatal(err)
	}
	callbackrecovery.SwitchInstallation(t, &fixture.options, clientC, fixture.clientB, fixture.daemonB)
	before := supervisorfixturepair.CapturePairFaultWitness(t, filepath.Dir(fixture.predecessor.ConfigPath))
	starts := testfile.Read(t, fixture.daemonStartLog)
	deps := fixture.dependencies()
	deps.InitialSupervisorExecutable = clientC
	result := migratePairFault(t, "stopped different-identity alias", fixture.root, deps, fixture.component)
	if result.code == 0 || result.err == nil || result.response.SupervisorControl.State != "unavailable" {
		t.Fatalf("different alias authorized a stopped generation: control=%+v err=%v", result.response.SupervisorControl, result.err)
	}
	supervisorfixturepair.AssertPairFaultWitness(t, filepath.Dir(fixture.predecessor.ConfigPath), before)
	callbackrecovery.RequireRetained(t, fixture.store, published, legacy)
	if !bytes.Equal(starts, testfile.Read(t, fixture.daemonStartLog)) || len(fixture.component.DaemonWaits()) != len(waits) {
		t.Fatal("different-identity stopped alias started a daemon")
	}
	fixture.evidence().Require(t, fixture.td)
	callbackrecovery.Finish(t, fixture.component, fixture.options, observerErrors)
}

func TestPublicSupervisorMigrateResumesPreparedCallback(t *testing.T) {
	for _, busy := range []bool{false, true} {
		name := "idle"
		if busy {
			name = "busy then idle"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			runPreparedCallbackMigrationRetry(t, busy)
		})
	}
}

func runPreparedCallbackMigrationRetry(t *testing.T, busy bool) {
	t.Helper()
	fixture := newHistoricalSupervisorFixturePaths(t)
	head, observerErrors := prepareLiveCallbackMigration(t, fixture)
	selected := prepareCallbackMigrationCandidate(t, fixture, fixture.component.SetupOptions(fixture.options))
	configBefore, err := os.Stat(selected.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	taskBefore := taskimage.Capture(t, fixture.root, fixture.req.TaskID)
	if busy {
		assertPreparedCallbackMigrationBusy(t, fixture, selected)
		historicalqueue.Ended(t, fixture.statusPath, fixture.req, fixture.receipt.NumericTaskID)
		if err = historicalqueue.AddGroup(fixture.statusPath, head.Name); err != nil {
			t.Fatal(err)
		}
	}
	result := migratePairFault(t, "prepared callback retry", fixture.root, fixture.dependencies(), fixture.component)
	if result.code != 0 || result.err != nil || result.response.SupervisorControl.State != "migrated" || result.response.SupervisorControl.NextAction != "retry_dispatch" {
		t.Fatalf("prepared callback retry failed: control=%+v err=%v", result.response.SupervisorControl, result.err)
	}
	assertLiveCallbackMigrationCompleted(t, fixture, head)
	if fixture.successor != selected {
		t.Fatalf("prepared callback retry changed selected B: got=%+v want=%+v", fixture.successor, selected)
	}
	configAfter, err := os.Stat(selected.ConfigPath)
	if err != nil || !os.SameFile(configBefore, configAfter) || !configBefore.ModTime().Equal(configAfter.ModTime()) {
		t.Fatalf("prepared callback retry rewrote the accepted config: %v", err)
	}
	if after := taskimage.Capture(t, fixture.root, fixture.req.TaskID); !taskimage.Equal(taskBefore, after) {
		t.Fatal("prepared callback retry changed committed task bytes")
	}
	fixture.evidence().Require(t, fixture.td)
	callbackrecovery.Finish(t, fixture.component, fixture.options, observerErrors)
}

func prepareCallbackMigrationCandidate(t *testing.T, fixture *historicalSupervisorFixture, options pueue.Options) supervisorref.SupervisorRef {
	t.Helper()
	before := len(fixture.component.DaemonWaits())
	err := pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		var prepareErr error
		fixture.current, prepareErr = migrationtarget.PrepareCurrentWithLock(ctx, fixture.root, fixture.dependencies().supervisorLookup(), options)
		fixture.component.OwnClient(fixture.current, prepareErr)
		return prepareErr
	})
	fixture.component.OwnDaemonClients(fixture.current, before)
	if err != nil {
		t.Fatal(err)
	}
	selected := fixture.current.Binding()
	fixture.replacement().RequireCandidate(t, selected)
	return selected
}

func assertPreparedCallbackMigrationBusy(t *testing.T, fixture *historicalSupervisorFixture, selected supervisorref.SupervisorRef) {
	t.Helper()
	runnerqueue.Stashed(t, fixture.statusPath, fixture.req.RootID, fixture.req.TaskID, fixture.receipt.NumericTaskID)
	status := testfile.Read(t, fixture.statusPath)
	identities := publishedPairIdentityFiles(t, fixture.root)
	taskBefore := taskimage.Capture(t, fixture.root, fixture.req.TaskID)
	result := migratePairFault(t, "busy prepared callback", fixture.root, fixture.dependencies(), fixture.component)
	control := result.response.SupervisorControl
	if result.code != 1 || control.State != "blocked" || control.NextAction != "wait_for_legacy_work" || !errors.Is(result.err, pueue.ErrPrivateSupervisorMigrationBusy) {
		t.Fatalf("prepared callback did not preserve busy refusal: control=%+v err=%v", control, result.err)
	}
	assertConfigDriftPredecessorRetained(t, fixture, identities, status)
	if after := taskimage.Capture(t, fixture.root, fixture.req.TaskID); !taskimage.Equal(taskBefore, after) {
		t.Fatal("busy prepared callback changed committed task bytes")
	}
	fixture.evidence().Require(t, fixture.td)
	callbackrecovery.RequireBusyTarget(t, fixture.store, selected)
}

func TestPublicSupervisorMigrateKeepsPublishedCallbackSuccessor(t *testing.T) {
	fixture := newHistoricalSupervisorFixturePaths(t)
	legacy, observerErrors := prepareLiveCallbackMigration(t, fixture)
	selected := publishCallbackMigrationBeforeAliasCleanup(t, fixture, legacy)
	callbackrecovery.RequireRetained(t, fixture.store, selected, legacy)
	callbackrecovery.RequirePending(t, fixture.store, fixture.current)
	starts := testfile.Read(t, fixture.daemonStartLog)
	historyPath := filepath.Join(fixture.root, ".supervisor", "migration-history.json")
	history := testfile.Read(t, historyPath)
	taskBefore := taskimage.Capture(t, fixture.root, fixture.req.TaskID)
	paths := []string{
		fixture.statusPath, historyPath, selected.ConfigPath,
		filepath.Join(fixture.root, ".supervisor", "supervisor.identity.json"),
		filepath.Join(fixture.root, ".supervisor", "daemon.identity.json"),
		filepath.Join(fixture.root, ".supervisor", "run", "pueue.pid"),
		filepath.Join(fixture.root, "inspection-group", "request.json"),
	}
	before := snapshotConfigDriftFiles(t, paths)
	result := migratePairFault(t, "published callback successor retry", fixture.root, fixture.dependencies(), fixture.component)
	control := result.response.SupervisorControl
	if result.code != 0 || result.err != nil || control.State != "migrated" || control.NextAction != "retry_dispatch" {
		t.Fatalf("published B retry did not finish existing private/group recovery: control=%+v err=%v", control, result.err)
	}
	assertLiveCallbackMigrationCompleted(t, fixture, legacy)
	if fixture.successor != selected || !maps.Equal(before, snapshotConfigDriftFiles(t, paths)) {
		t.Fatal("published B retry changed canonical B, queue, identity or original inspection provenance")
	}
	if !bytes.Equal(starts, testfile.Read(t, fixture.daemonStartLog)) || !bytes.Equal(history, testfile.Read(t, historyPath)) {
		t.Fatal("published B retry demoted the generation, started another daemon, or changed private history")
	}
	if after := taskimage.Capture(t, fixture.root, fixture.req.TaskID); !taskimage.Equal(taskBefore, after) {
		t.Fatal("published B retry changed committed task bytes")
	}
	fixture.evidence().Require(t, fixture.td)
	callbackrecovery.Finish(t, fixture.component, fixture.options, observerErrors)
}

func TestPublicSupervisorMigrateRefusesUnprovenPublishedCallbackHistory(t *testing.T) {
	for _, name := range []string{"missing history", "corrupt history"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fixture := newHistoricalSupervisorFixturePaths(t)
			legacy, observerErrors := prepareLiveCallbackMigration(t, fixture)
			selected := publishCallbackMigrationBeforeAliasCleanup(t, fixture, legacy)
			callbackrecovery.RequireRetained(t, fixture.store, selected, legacy)
			callbackfault.Damage(t, fixture.root, fixture.predecessor, name)
			paths := append(configDriftDurableFiles(t, fixture), fixture.statusPath,
				filepath.Join(fixture.root, ".supervisor", "supervisor.identity.json"),
				filepath.Join(fixture.root, ".supervisor", "daemon.identity.json"),
				filepath.Join(fixture.root, ".supervisor", "migration-history.json"),
				filepath.Join(fixture.root, "inspection-group", "request.json"),
				filepath.Join(fixture.root, "inspection-group", "migration.json"))
			before := snapshotConfigDriftFiles(t, paths)
			result := migratePairFault(t, name, fixture.root, fixture.dependencies(), fixture.component)
			if result.code != 1 || !errors.Is(result.err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
				t.Fatalf("unproven private history authorized callback retirement: control=%+v err=%v", result.response.SupervisorControl, result.err)
			}
			if !maps.Equal(before, snapshotConfigDriftFiles(t, paths)) {
				t.Fatal("history refusal changed canonical B, history, queue, task, alias or group intent")
			}
			callbackrecovery.RequireRetained(t, fixture.store, selected, legacy)
			fixture.evidence().Require(t, fixture.td)
			callbackrecovery.Finish(t, fixture.component, fixture.options, observerErrors)
		})
	}
}

func TestInspectionCallbackMigrationRefusesUnrelatedHead(t *testing.T) {
	fixture := newHistoricalSupervisorFixturePaths(t)
	prepareCommittedHistoricalCallbackTask(t, fixture)
	unrelated := fixture.predecessor
	unrelated.ConfigDigest = taskdigest.ComputeSHA256([]byte("unrelated inspection configuration\n"))
	// The group owner can store a valid request without granting private
	// generation authority. No migration/completion edge connects this head.
	group, err := inspectiongroup.OpenGroupContext(t.Context(), fixture.store, unrelated)
	if err != nil {
		t.Fatal(err)
	}
	if err = group.Close(); err != nil {
		t.Fatal(err)
	}
	head := historicalgroup.Head(t, fixture.store)
	if head.Supervisor != unrelated || supervisorref.SameSupervisorIdentity(head.Supervisor, fixture.predecessor) {
		t.Fatal("fixture did not read a valid unrelated inspection head")
	}
	observerErrors := prepareMissingHistoricalCallbackPair(t, fixture, head)
	prepareCallbackMigrationCandidate(t, fixture, fixture.component.SetupOptions(fixture.options))
	paths := append(configDriftDurableFiles(t, fixture), fixture.statusPath,
		filepath.Join(fixture.root, ".supervisor", "supervisor.identity.json"),
		filepath.Join(fixture.root, ".supervisor", "daemon.identity.json"),
		filepath.Join(fixture.root, "inspection-group", "request.json"),
		filepath.Join(fixture.root, "inspection-group", "migration.json"))
	before := snapshotConfigDriftFiles(t, paths)
	err = pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		return supervisorgroup.MigrateInspectionSupervisorLocked(ctx, fixture.store, fixture.current, pueue.DefaultObservationTimeout)
	})
	if !errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) || errors.Is(err, grouprecord.ErrGroupMigrationRequired) {
		t.Fatalf("unrelated head bypassed the existing candidate recovery refusal: %v", err)
	}
	if !maps.Equal(before, snapshotConfigDriftFiles(t, paths)) {
		t.Fatal("unrelated head granted a migration intent or changed predecessor evidence")
	}
	callbackrecovery.RequireNoIntent(t, fixture.root)
	fixture.evidence().Require(t, fixture.td)
	select {
	case observerErr := <-observerErrors:
		t.Fatal(observerErr)
	default:
	}
}

func TestInspectionCallbackMigrationRejectsDifferentPreparedInstallation(t *testing.T) {
	fixture := newHistoricalSupervisorFixturePaths(t)
	legacy, observerErrors := prepareLiveCallbackMigration(t, fixture)
	selected := publishCallbackMigrationBeforeAliasCleanup(t, fixture, legacy)
	status := testfile.Read(t, fixture.statusPath)
	clientC, daemonC := retargeting.Install(t, fixture.pairFiles(), fixture.store.RootID)
	// The existing retarget fixture initializes an empty status. Preserve the
	// original committed queue row before any migration consumer observes C.
	if err := os.WriteFile(fixture.statusPath, status, 0o600); err != nil {
		t.Fatal(err)
	}
	candidate := callbackrecovery.BindPublished(t, fixture.component, fixture.options, clientC, daemonC)
	if !supervisorref.SameSupervisorIdentity(selected, candidate.Binding()) || candidate.Binding().ClientExecutable == selected.ClientExecutable {
		t.Fatal("fixture did not prepare a different installed pair for the same logical config")
	}
	paths := append(configDriftDurableFiles(t, fixture), fixture.statusPath,
		filepath.Join(fixture.root, ".supervisor", "supervisor.identity.json"),
		filepath.Join(fixture.root, ".supervisor", "daemon.identity.json"),
		filepath.Join(fixture.root, ".supervisor", "migration-history.json"),
		filepath.Join(fixture.root, "inspection-group", "request.json"),
		filepath.Join(fixture.root, "inspection-group", "migration.json"))
	before := snapshotConfigDriftFiles(t, paths)
	err := pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		return supervisorgroup.MigrateInspectionSupervisorLocked(ctx, fixture.store, candidate, pueue.DefaultObservationTimeout)
	})
	if !errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) || errors.Is(err, queueprotocol.ErrBinding) {
		t.Fatalf("prepared installed C bypassed the existing candidate recovery refusal: %v", err)
	}
	if !maps.Equal(before, snapshotConfigDriftFiles(t, paths)) {
		t.Fatal("prepared C changed canonical B, history, queue, task, alias or group intent")
	}
	callbackrecovery.RequireRetained(t, fixture.store, selected, legacy)
	fixture.evidence().Require(t, fixture.td)
	callbackrecovery.Finish(t, fixture.component, fixture.options, observerErrors)
}

func TestInspectionCallbackMigrationAcceptsRefreshedVersionDiagnostic(t *testing.T) {
	fixture := newHistoricalSupervisorFixturePaths(t)
	legacy, observerErrors := prepareLiveCallbackMigration(t, fixture)
	selected := publishCallbackMigrationBeforeAliasCleanup(t, fixture, legacy)
	pid := filepath.Join(fixture.root, ".supervisor", "run", "pueue.pid")
	source := historicalpair.Client("B", fixture.readyPath, pid, fixture.statusPath, fixture.commandLog)
	execfixture.WriteExecutable(t, fixture.clientB, strings.ReplaceAll(source, "pueue 4.0.4", "pueue 4.0.5"))
	candidate := callbackrecovery.BindPublished(t, fixture.component, fixture.options, fixture.clientB, fixture.daemonB)
	refreshed := candidate.Binding()
	if refreshed.ObservedVersion == selected.ObservedVersion {
		t.Fatal("fixture did not bind a valid refreshed version for the same installed logical target")
	}
	refreshed.ObservedVersion = selected.ObservedVersion
	if refreshed != selected {
		t.Fatal("refreshed candidate changed fields other than the version diagnostic")
	}
	starts := testfile.Read(t, fixture.daemonStartLog)
	historyPath := filepath.Join(fixture.root, ".supervisor", "migration-history.json")
	history := testfile.Read(t, historyPath)
	queue := testfile.Read(t, fixture.statusPath)
	taskBefore := taskimage.Capture(t, fixture.root, fixture.req.TaskID)
	result := migratePairFault(t, "refreshed version public retry", fixture.root, fixture.dependencies(), fixture.component)
	control := result.response.SupervisorControl
	if result.code != 0 || result.err != nil || control.State != "migrated" || control.NextAction != "retry_dispatch" {
		t.Fatalf("refreshed version blocked public private/group retry: control=%+v err=%v", control, result.err)
	}
	assertLiveCallbackMigrationCompleted(t, fixture, legacy)
	if fixture.successor != selected || !bytes.Equal(starts, testfile.Read(t, fixture.daemonStartLog)) {
		t.Fatal("version refresh changed canonical B or started a daemon")
	}
	if !bytes.Equal(history, testfile.Read(t, historyPath)) || !bytes.Equal(queue, testfile.Read(t, fixture.statusPath)) {
		t.Fatal("version refresh changed private history or the original queue")
	}
	if after := taskimage.Capture(t, fixture.root, fixture.req.TaskID); !taskimage.Equal(taskBefore, after) {
		t.Fatal("version refresh changed original task bytes")
	}
	fixture.evidence().Require(t, fixture.td)
	callbackrecovery.Finish(t, fixture.component, fixture.options, observerErrors)
}

func publishCallbackMigrationBeforeAliasCleanup(t *testing.T, fixture *historicalSupervisorFixture, legacy grouprecord.GroupRequestRecord) supervisorref.SupervisorRef {
	t.Helper()
	return callbackrecovery.PublishBeforeAliasCleanup(t, fixture.component, fixture.store, fixture.options, legacy, func(options pueue.Options) (supervisorref.SupervisorRef, *pueue.Client) {
		selected := prepareCallbackMigrationCandidate(t, fixture, options)
		return selected, fixture.current
	})
}

func TestInspectionCallbackMigrationRefusesUntrustedPredecessorState(t *testing.T) {
	for _, name := range []string{"different alias identity", "corrupt head", "corrupt private binding", "corrupt alias"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			fixture := newHistoricalSupervisorFixturePaths(t)
			_, observerErrors := prepareLiveCallbackMigration(t, fixture)
			prepareCallbackMigrationCandidate(t, fixture, fixture.component.SetupOptions(fixture.options))
			callbackfault.Damage(t, fixture.root, fixture.predecessor, name)
			paths := append(configDriftDurableFiles(t, fixture),
				fixture.statusPath, fixture.predecessor.ConfigPath,
				filepath.Join(fixture.root, "inspection-group", "request.json"),
				filepath.Join(fixture.root, "inspection-group", "migration.json"),
				filepath.Join(fixture.root, ".supervisor", "supervisor.identity.json"),
				filepath.Join(fixture.root, ".supervisor", "daemon.identity.json"))
			before := snapshotConfigDriftFiles(t, paths)
			err := pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
				return supervisorgroup.MigrateInspectionSupervisorLocked(ctx, fixture.store, fixture.current, pueue.DefaultObservationTimeout)
			})
			callbackfault.RequireCause(t, name, err)
			if after := snapshotConfigDriftFiles(t, paths); !maps.Equal(before, after) {
				t.Fatal("refused callback migration changed task, queue, generation, alias or migration intent")
			}
			callbackrecovery.RequireNoIntent(t, fixture.root)
			fixture.evidence().Require(t, fixture.td)
			select {
			case observerErr := <-observerErrors:
				t.Fatal(observerErr)
			default:
			}
		})
	}
}

func prepareLiveCallbackMigration(t *testing.T, fixture *historicalSupervisorFixture) (grouprecord.GroupRequestRecord, <-chan error) {
	t.Helper()
	prepareCommittedHistoricalCallbackTask(t, fixture)
	generationrecord.WriteGroup(t, fixture.store, fixture.predecessor)
	head := historicalgroup.Head(t, fixture.store)
	return head, prepareMissingHistoricalCallbackPair(t, fixture, head)
}

func prepareCommittedHistoricalCallbackTask(t *testing.T, fixture *historicalSupervisorFixture) {
	t.Helper()
	workspace, _ := prepareHistoricalSupervisorExecutables(t, fixture)
	fixture.options = nativecallbacks.Default().ApplyTo(pueue.Options{
		ObservationTimeout:         pueue.DefaultObservationTimeout,
		Environment:                pueueenv.Default(),
		PrivateTerminalEventRunner: fixture.runner,
	})
	prepareHistoricalSupervisorTask(t, fixture, workspace)
	historicallifetime.Record(t, fixture.td)
	outcome, err := fixtureturn.Seal(fixture.td, predicateref.FixturePredicateRef(), "completed migration fixture\n", func() error { return nil })
	if err != nil || outcome == nil || outcome.Verdict != task.VerdictCommitted {
		t.Fatalf("commit original admitted task: outcome=%+v err=%v", outcome, err)
	}
}

func prepareMissingHistoricalCallbackPair(t *testing.T, fixture *historicalSupervisorFixture, head grouprecord.GroupRequestRecord) <-chan error {
	t.Helper()
	observerErrors := historicalqueue.ObserveGroup(t, fixture.statusPath, &fixture.options, head.Name)
	migrationreadiness.ConfirmEnded(t, fixture.store, fixture.td, fixture.evidence(), fixture.statusPath, fixture.predecessorClient)
	if err := historicalqueue.AddGroup(fixture.statusPath, head.Name); err != nil {
		t.Fatal(err)
	}
	previous := fixture.component.DaemonWaits()
	if len(previous) != 1 {
		t.Fatalf("live predecessor Wait count=%d, want one actual Start", len(previous))
	}
	select {
	case <-previous[0].Done():
		t.Fatal("predecessor exited before callback migration")
	default:
	}
	fixture.replacement().RetainShutdown(t, fixture.component, fixture.options, previous[0])
	callbackrecovery.SwitchInstallation(t, &fixture.options, fixture.clientB, fixture.clientA, fixture.daemonA)
	return observerErrors
}

// closeHistoricalMigrationGhostTaskData proves that the incidental rowless
// ordinary task blocks maintenance before adding synthetic closure DATA. The
// real component daemon still has its original Start/Wait owner; no task worker,
// native scope or OS absence is observed or claimed by these journal writes.
func closeHistoricalMigrationGhostTaskData(t *testing.T, fixture *historicalSupervisorFixture) {
	t.Helper()
	assertHistoricalMigrationGhostBlocksMaintenance(t, fixture)
	historicallifetime.RecordRowless(t, fixture.store, fixture.td, fixture.evidence())
}

func assertHistoricalMigrationGhostBlocksMaintenance(t *testing.T, fixture *historicalSupervisorFixture) {
	t.Helper()
	published, found, err := bindingrecord.Read(fixture.root)
	if err != nil || !found || published != fixture.predecessor {
		t.Fatalf("ghost fixture lost its full published predecessor: binding=%+v found=%t err=%v", published, found, err)
	}
	client, err := pueue.BindSavedForMigrationWithClient(t.Context(), published, fixture.clientA, fixture.dependencies().SupervisorOptions)
	fixture.component.OwnClient(client, err)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := client.Snapshot(t.Context())
	if err = errors.Join(err, client.CloseAfterPending(err)); err != nil {
		t.Fatal(err)
	}
	migrationreadiness.RequireBlocked(t, fixture.store, fixture.evidence(), published, snapshot.Jobs)
}

func assertLiveCallbackMigrationCompleted(t *testing.T, fixture *historicalSupervisorFixture, legacy grouprecord.GroupRequestRecord) {
	t.Helper()
	active, found, err := bindingrecord.Read(fixture.root)
	if err != nil || !found {
		t.Fatalf("read callback successor: found=%t err=%v", found, err)
	}
	installedpair.Require(t, active, fixture.clientB, fixture.daemonB)
	if active.ConfigDigest == fixture.predecessor.ConfigDigest || supervisorref.SameSupervisorIdentity(active, fixture.predecessor) {
		t.Fatal("callback replacement did not change logical supervisor identity")
	}
	fixture.successor = active
	fixture.transition().RequireRecovered(t)
	callbackrecovery.RequireCompletedGroup(t, fixture.store, legacy, active)
}

func assertStoppedInstalledMigrationCompleted(t *testing.T, fixture *historicalSupervisorFixture, head grouprecord.GroupRequestRecord) {
	t.Helper()
	active, found, err := bindingrecord.Read(fixture.root)
	if err != nil || !found {
		t.Fatalf("read completed private successor: found=%t err=%v", found, err)
	}
	installedpair.Require(t, active, fixture.clientB, fixture.daemonB)
	fixture.successor = active
	fixture.transition().RequireInstalledGroup(t, fixture.store, head)
	client, err := pueue.NewClient(active, fixture.dependencies().SupervisorOptions)
	fixture.component.OwnClient(client, err)
	if err != nil {
		t.Fatal(err)
	}
	if err = client.Ready(t.Context()); err != nil {
		t.Fatalf("committed B does not accept its status protocol: %v", err)
	}
	fixture.evidence().Require(t, fixture.td)
}

func runStoppedHistoricalMigrationRefusal(t *testing.T, missing bool) {
	t.Helper()
	fixture := newHistoricalInstallationMigrationFixture(t, missing)
	generationrecord.WriteGroup(t, fixture.store, fixture.predecessor)
	head := historicalgroup.Head(t, fixture.store)
	fixture.pairFiles().Stop(t, fixture.component, fixture.options, fixture.predecessorClient)
	configPath := supervisorroot.ConfigPath(fixture.root)
	configBefore := testfile.Read(t, configPath)
	privateBefore := supervisorfixturepair.CapturePairFaultWitness(t, filepath.Dir(configPath))
	if privateBefore["migration.json"].Present || privateBefore["migration-history.json"].Present {
		t.Fatal("stopped fixture already authorized a migration")
	}
	startsBefore := testfile.Read(t, fixture.daemonStartLog)
	taskBefore := taskimage.Capture(t, fixture.root, fixture.req.TaskID)
	deps := withSupervisorProbeRouting(t, fixture.dependencies(), fixture.component)
	result := supervisorMigrate(fixture.root, deps, statusfixture.MigrationResponse())
	if result.code == 0 || result.err == nil {
		t.Fatal("fresh migration accepted a stopped historical generation")
	}
	control := result.response.SupervisorControl
	if control.ReasonCode != "historical_target_not_ready" || control.NextAction != "stop_and_report" || !errors.Is(result.err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("stopped historical migration lost its refusal reason or action: %+v: %v", control, result.err)
	}
	supervisorfixturepair.AssertPairFaultWitness(t, filepath.Dir(configPath), privateBefore)
	if !bytes.Equal(configBefore, testfile.Read(t, configPath)) {
		t.Fatal("refused stopped migration changed historical config")
	}
	if !bytes.Equal(startsBefore, testfile.Read(t, fixture.daemonStartLog)) {
		t.Fatal("refused stopped migration started a daemon")
	}
	if after := taskimage.Capture(t, fixture.root, fixture.req.TaskID); !taskimage.Equal(taskBefore, after) {
		t.Fatal("refused stopped migration changed historical task bytes")
	}
	historicalgroup.RequireUnchanged(t, fixture.store, head)
}

func newHistoricalInstallationMigrationFixture(t *testing.T, missing bool) *historicalSupervisorFixture {
	t.Helper()
	fixture := newHistoricalSupervisorFixturePaths(t)
	workspace, _ := prepareHistoricalSupervisorExecutables(t, fixture)
	fixture.options = historicalpair.Options()
	bindHistoricalSupervisorFixture(t, fixture)
	historical, legacy := historicalpair.PublishLegacy(t, fixture.component, fixture.store, fixture.predecessor, fixture.options, fixture.clientB)
	fixture.predecessor, fixture.predecessorClient, fixture.current = historical, legacy, legacy
	brief := []byte("historical installation migration")
	fixture.req = historicaltask.Record(fixture.store.RootID, workspace, brief)
	profile := fixtureturn.ExecutionProfile(&fixture.req, fixture.provider, nil)
	fixture.meta = tasktaskmeta.NewMeta(fixture.req, profile, historical, fixture.runner, metarecord.RunnerOwnershipCustom, "historical-supervisor-test")
	var err error
	fixture.td, err = fixture.store.CreateTask(fixture.req.TaskID, &fixture.req, brief, &fixture.meta)
	fixture.component.OwnTask(fixture.td)
	if err != nil {
		t.Fatal(err)
	}
	recordHistoricalSupervisorAdmission(t, fixture)
	if missing {
		historicalpair.Remove(t, fixture.clientA, fixture.daemonA)
	}
	return fixture
}

func TestExplicitMigrationResumesPrivateJournal(t *testing.T) {
	t.Parallel()
	fixture := newHistoricalSupervisorFixturePaths(t)
	seed, err := taskdir.InitStore(fixture.root)
	if err != nil {
		t.Fatal(err)
	}
	rootID := seed.RootID
	if err = seed.Close(); err != nil {
		t.Fatal(err)
	}
	workspace, _ := prepareHistoricalSupervisorExecutables(t, fixture)
	pid := filepath.Join(fixture.root, ".supervisor", "run", "pueue.pid")
	for _, installed := range []struct{ path, generation string }{{fixture.clientA, "A"}, {fixture.clientB, "B"}} {
		source := historicalpair.Client(installed.generation, fixture.readyPath, pid, fixture.statusPath, fixture.commandLog)
		old := `"default":{"status":"Running","parallel_tasks":0}`
		groups := old + `,"delegation-inspection-` + rootID + `":{"status":"Running","parallel_tasks":1}`
		execfixture.WriteExecutable(t, installed.path, strings.ReplaceAll(source, old, groups))
	}
	fixture.options = historicalpair.Options()
	prepareHistoricalSupervisorTask(t, fixture, workspace)
	generationrecord.WriteGroup(t, fixture.store, fixture.predecessor)
	if err = os.WriteFile(fixture.statusPath, []byte(`{"tasks":{},"groups":{"default":{"status":"Running","parallel_tasks":0}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	blocked := fixture.options
	blocked.PrivateMigrationAuthorizer = func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) error {
		return pueue.ErrPrivateSupervisorMigrationBusy
	}
	err = pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		current, prepareErr := migrationtarget.PrepareCurrentWithLock(ctx, fixture.root, fixture.dependencies().supervisorLookup(), blocked)
		if prepareErr != nil {
			return prepareErr
		}
		migrationErr := current.MigratePrivateSupervisorWithLock(ctx, fixture.root)
		return errors.Join(migrationErr, current.CloseAfterPending(migrationErr))
	})
	if !errors.Is(err, pueue.ErrPrivateSupervisorMigrationBusy) {
		t.Fatalf("fixture did not interrupt the real migration path: %v", err)
	}
	if err = os.Remove(fixture.statusPath); err != nil {
		t.Fatal(err)
	}
	deps := withSupervisorProbeRouting(t, fixture.dependencies(), fixture.component)
	result := supervisorMigrate(fixture.root, deps, statusfixture.MigrationResponse())
	if result.code != 0 || result.err != nil || result.response.SupervisorControl.State != "migrated" {
		t.Fatalf("explicit retry did not resume pending private journal: code=%d err=%v control=%+v", result.code, result.err, result.response.SupervisorControl)
	}
}

func prepareInterruptedInspectionMigration(t *testing.T, scenario *historicalInspectionMigrationScenario, packagePaths bool) {
	t.Helper()
	fixture := scenario.fixture
	blocked := fixture.options
	blocked.PrivateMigrationAuthorizer = func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) error {
		return pueue.ErrPrivateSupervisorMigrationBusy
	}
	err := pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		var current *pueue.Client
		var prepareErr error
		if packagePaths {
			current, prepareErr = pueue.PreparePrivateForMigrationWithLock(ctx, fixture.clientB, fixture.daemonB, fixture.root, blocked)
		} else {
			current, prepareErr = migrationtarget.PrepareCurrentWithLock(ctx, fixture.root, fixture.dependencies().supervisorLookup(), blocked)
		}
		fixture.component.OwnClient(current, prepareErr)
		if prepareErr != nil {
			return prepareErr
		}
		if prepareErr = fixture.current.Close(); prepareErr != nil {
			return errors.Join(prepareErr, current.Close())
		}
		fixture.current = current
		scenario.successorGroup.Supervisor = current.Binding()
		if prepareErr = groupmigration.PrepareAlternatives(ctx, fixture.store, scenario.legacyGroup, scenario.successorGroup); prepareErr != nil {
			return prepareErr
		}
		migrationErr := current.MigratePrivateSupervisorWithLock(ctx, fixture.root)
		fixture.component.OwnClient(current, migrationErr)
		return migrationErr
	})
	if !errors.Is(err, pueue.ErrPrivateSupervisorMigrationBusy) {
		t.Fatalf("fixture did not create both pending journals: %v", err)
	}
}

func TestExplicitMigrationFinishesRecordedInspectionSuccessor(t *testing.T) {
	t.Parallel()
	scenario := newHistoricalInspectionMigrationScenario(t)
	fixture := scenario.fixture
	prepareInterruptedInspectionMigration(t, scenario, false)
	pid := filepath.Join(fixture.root, ".supervisor", "run", "pueue.pid")
	execfixture.WriteExecutable(t, fixture.clientB, historicalpair.Client("B", fixture.readyPath, pid, fixture.statusPath, fixture.commandLog)+"\n# later installation\n")
	execfixture.WriteExecutable(t, fixture.daemonB, historicalpair.Daemon("B", fixture.readyPath, pid, fixture.daemonStartLog)+"\n# later installation\n")
	status := `{"tasks":{},"groups":{"default":{"status":"Running","parallel_tasks":0},"delegation-inspection-` + fixture.store.RootID + `":{"status":"Running","parallel_tasks":1}}}`
	if err := os.WriteFile(fixture.statusPath, []byte(status), 0o600); err != nil {
		t.Fatal(err)
	}
	deps := withSupervisorProbeRouting(t, fixture.dependencies(), fixture.component)
	result := supervisorMigrate(fixture.root, deps, statusfixture.MigrationResponse())
	if result.code != 0 || result.err != nil {
		t.Fatalf("recorded successor was displaced by later installation: %v", result.err)
	}
	active, found, err := bindingrecord.Read(fixture.root)
	if err != nil || !found || active != scenario.successorGroup.Supervisor {
		t.Fatalf("wrong pending successor committed: %+v found=%t err=%v", active, found, err)
	}
	complete, err := inspectiongroup.GroupMigrationComplete(t.Context(), fixture.store, scenario.legacyGroup, scenario.successorGroup)
	if err != nil || !complete {
		t.Fatalf("exact inspection edge was not completed: %t %v", complete, err)
	}
}

func TestMissingMigrationInstallationPreservesBoundaryErrors(t *testing.T) {
	scenario := newHistoricalInspectionMigrationScenario(t)
	fixture := scenario.fixture
	prepareInterruptedInspectionMigration(t, scenario, true)
	path := filepath.Join(fixture.root, ".supervisor", "migration.json")
	before := testfile.Read(t, path)
	proposals := retargeting.Capture(t, fixture.root)
	commands := testfile.Read(t, fixture.commandLog)
	starts := testfile.Read(t, fixture.daemonStartLog)
	// Re-author only fixture-owned script source so the existing finalizer can
	// close its original native waits even when the assertions fail.
	t.Cleanup(func() {
		pid := filepath.Join(fixture.root, ".supervisor", "run", "pueue.pid")
		execfixture.WriteExecutable(t, fixture.clientB, historicalpair.Client("B", fixture.readyPath, pid, fixture.statusPath, fixture.commandLog))
		execfixture.WriteExecutable(t, fixture.daemonB, historicalpair.Daemon("B", fixture.readyPath, pid, fixture.daemonStartLog))
	})
	for _, accepted := range []string{fixture.clientB, fixture.daemonB} {
		if err := os.Remove(accepted); err != nil {
			t.Fatal(err)
		}
	}
	result := supervisorMigrate(fixture.root, fixture.dependencies(), statusfixture.MigrationResponse())
	if result.code == 0 || !errors.Is(result.err, queueprotocol.ErrConfiguration) || !errors.Is(result.err, os.ErrNotExist) {
		t.Fatalf("missing current installation lost its original cause: %v", result.err)
	}
	err := pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		options := componentfixture.PublicationOptions(t, fixture.root, fixture.component, fixture.options)
		client, prepareErr := migrationtarget.PrepareInspectionWithLock(ctx, fixture.store, scenario.legacyGroup, fixture.dependencies().supervisorLookup(), options)
		fixture.component.OwnClient(client, prepareErr)
		return prepareErr
	})
	retargeting.RequirePendingCause(t, err)
	if !bytes.Equal(commands, testfile.Read(t, fixture.commandLog)) {
		t.Fatal("unavailable current selection issued a supervisor command")
	}
	clientC, daemonC := retargeting.Install(t, fixture.pairFiles(), fixture.store.RootID)
	if err = os.Remove(daemonC); err != nil {
		t.Fatal(err)
	}
	deps := fixture.dependencies()
	deps.InitialSupervisorExecutable = clientC
	deps = withSupervisorProbeRouting(t, deps, fixture.component)
	result = supervisorMigrate(fixture.root, deps, statusfixture.MigrationResponse())
	if result.code == 0 || result.err == nil {
		t.Fatal("pending migration accepted an installation with no daemon")
	}
	if result.response.SupervisorControl == nil || result.response.SupervisorControl.ReasonCode != "transition_pending" {
		t.Fatalf("pending migration lost its refusal reason: %+v", result.response.SupervisorControl)
	}
	if !bytes.Equal(before, testfile.Read(t, path)) {
		t.Fatal("refused target rewrote accepted migration")
	}
	retargeting.RequireUnchanged(t, proposals)
	if !bytes.Equal(starts, testfile.Read(t, fixture.daemonStartLog)) {
		t.Fatal("refused preparation started a daemon")
	}
}

func TestExplicitMigrationSelectsInstalledSuccessorBeforeShutdown(t *testing.T) {
	t.Parallel()
	for _, window := range []struct {
		name           string
		privateJournal bool
		appendSelected bool
	}{
		{name: "prepared private journal", privateJournal: true},
		{name: "unique unavailable inspection proposal only"},
		{name: "selected proposal already appended", privateJournal: true, appendSelected: true},
		{name: "ambiguous inspection proposals only", appendSelected: true},
	} {
		t.Run(window.name, func(t *testing.T) {
			t.Parallel()
			scenario := newRetargetableInspectionMigration(t, window.privateJournal)
			fixture := scenario.fixture
			proposals := retargeting.Capture(t, fixture.root)
			privatePath := filepath.Join(fixture.root, ".supervisor", "migration.json")
			var privateBefore []byte
			if window.privateJournal {
				privateBefore = testfile.Read(t, privatePath)
			}
			clientC, daemonC := retargeting.Install(t, fixture.pairFiles(), fixture.store.RootID)
			closeHistoricalMigrationGhostTaskData(t, fixture)
			proposal := retargeting.Proposal{Legacy: scenario.legacyGroup, Accepted: scenario.successorGroup, Client: clientC, Daemon: daemonC}
			selected := proposal.Prepare(t, fixture.component, fixture.store, fixture.options, window.appendSelected)
			if window.privateJournal && !bytes.Equal(privateBefore, testfile.Read(t, privatePath)) {
				t.Fatal("preparing C's inspection proposal replaced the existing private B journal")
			}
			retargeting.RemoveAccepted(t, fixture.current, fixture.clientB, fixture.daemonB)
			deps := fixture.dependencies()
			deps.InitialSupervisorExecutable = clientC
			shutdownOrder := retargeting.BeforeShutdown(t, fixture.store, selected.Supervisor, &deps.SupervisorOptions)
			deps = withSupervisorProbeRouting(t, deps, fixture.component)
			result := supervisorMigrate(fixture.root, deps, statusfixture.MigrationResponse())
			shutdownOrder()
			retargeting.RequireUnchanged(t, proposals)
			retargeting.RequireIncomplete(t, fixture.store, scenario.legacyGroup, scenario.successorGroup)
			if result.code != 0 || result.err != nil || result.response.SupervisorControl.State != "migrated" {
				t.Fatalf("installed C did not supersede missing pre-shutdown B: code=%d control=%+v err=%v", result.code, result.response.SupervisorControl, result.err)
			}
			retargeting.RequireCompleted(t, fixture.store, scenario.legacyGroup, selected, fixture.daemonStartLog)
		})
	}
}

// The private migration owner writes the stopped phase; the fault only denies
// further progress after that durable commit, before any successor Start.
func prepareStoppedInspectionMigration(t *testing.T, scenario *historicalInspectionMigrationScenario) {
	t.Helper()
	fixture := scenario.fixture
	prepareInterruptedInspectionMigration(t, scenario, true)
	fault, options := groupmigration.StopAfterCommit(fixture.component, fixture.options)
	err := pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		current, prepareErr := pueue.PreparePrivateForMigrationWithLock(ctx, fixture.clientB, fixture.daemonB, fixture.root, options)
		fixture.component.OwnClient(current, prepareErr)
		if prepareErr != nil {
			return prepareErr
		}
		fixture.current = current
		migrationErr := current.MigratePrivateSupervisorWithLock(ctx, fixture.root)
		fixture.component.OwnClient(current, migrationErr)
		return migrationErr
	})
	fault.RequireStopped(t, fixture.component, fixture.options, scenario.successorGroup.Supervisor, err)
}

func TestExplicitMigrationRefusesMissingRecordedSuccessorAfterShutdown(t *testing.T) {
	t.Parallel()
	scenario := newHistoricalInspectionMigrationScenario(t)
	fixture := scenario.fixture
	t.Logf("owned component fixture: %s", fixture.component.Base())
	prepareStoppedInspectionMigration(t, scenario)
	clientC, _ := retargeting.Install(t, fixture.pairFiles(), fixture.store.RootID)
	privateBase := filepath.Join(fixture.root, ".supervisor")
	retargeting.RequireNoConfigStage(t, privateBase)
	privateBefore := supervisorfixturepair.CapturePairFaultWitness(t, privateBase)
	configBefore := testfile.Read(t, supervisorroot.ConfigPath(fixture.root))
	proposals := retargeting.Capture(t, fixture.root)
	requestPath := filepath.Join(fixture.root, "inspection-group", "request.json")
	requestBefore := testfile.Read(t, requestPath)
	taskBefore := taskimage.Capture(t, fixture.root, fixture.req.TaskID)
	commands := testfile.Read(t, fixture.commandLog)
	starts := testfile.Read(t, fixture.daemonStartLog)
	if string(starts) != "A\n" {
		t.Fatalf("stopped boundary started a successor: %q", starts)
	}
	retargeting.RemoveAccepted(t, fixture.current, fixture.clientB, fixture.daemonB)
	deps := fixture.dependencies()
	deps.InitialSupervisorExecutable = clientC
	result := supervisorMigrate(fixture.root, withSupervisorProbeRouting(t, deps, fixture.component), statusfixture.MigrationResponse())
	retargeting.RequirePendingCause(t, result.err)
	control := result.response.SupervisorControl
	if result.code == 0 || control == nil || control.ReasonCode != "transition_pending" || control.NextAction != "stop_and_report" {
		t.Fatalf("missing pinned successor lost actionable refusal: code=%d control=%+v err=%v", result.code, control, result.err)
	}
	retargeting.RequireNoConfigStage(t, privateBase)
	supervisorfixturepair.AssertPairFaultWitness(t, privateBase, privateBefore)
	retargeting.RequireUnchanged(t, proposals)
	if !maps.EqualFunc(proposals, retargeting.Capture(t, fixture.root), bytes.Equal) || !bytes.Equal(requestBefore, testfile.Read(t, requestPath)) {
		t.Fatal("refusal appended a replacement proposal or changed the original group request")
	}
	if !bytes.Equal(configBefore, testfile.Read(t, supervisorroot.ConfigPath(fixture.root))) {
		t.Error("refusal changed configuration")
	}
	retargeting.RequireDiagnostic(t, commands, testfile.Read(t, fixture.commandLog), control.DiagnosticSnapshotAt)
	if !bytes.Equal(starts, testfile.Read(t, fixture.daemonStartLog)) {
		t.Error("refusal started an alternate daemon")
	}
	if waits := len(fixture.component.DaemonWaits()); waits != 1 {
		t.Errorf("refusal changed daemon Wait count: got %d, want 1", waits)
	}
	if t.Failed() {
		t.FailNow()
	}
	if after := taskimage.Capture(t, fixture.root, fixture.req.TaskID); !taskimage.Equal(taskBefore, after) {
		t.Fatal("refusal changed historical task evidence")
	}
}

func newRetargetableInspectionMigration(t *testing.T, privateJournal bool) *historicalInspectionMigrationScenario {
	t.Helper()
	// This existing fixture registers original-config restoration before the
	// first retargeting write, while the component owner retains A's real Wait.
	fixture := newPublishedConfigDriftFixture(t)
	legacyGroup, migrated, err := inspectiongroup.ReadGroupHead(t.Context(), fixture.store)
	if err != nil || migrated {
		t.Fatalf("retargeting fixture lost A's group head: migrated=%t err=%v", migrated, err)
	}
	var successor *pueue.Client
	err = pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		var prepareErr error
		options := componentfixture.PublicationOptions(t, fixture.root, fixture.component, fixture.options)
		successor, prepareErr = pueue.PreparePrivateForMigrationWithLock(ctx, fixture.clientB, fixture.daemonB, fixture.root, options)
		fixture.component.OwnClient(successor, prepareErr)
		return prepareErr
	})
	if err != nil {
		t.Fatal(err)
	}
	fixture.current, fixture.successor = successor, successor.Binding()
	successorGroup := legacyGroup
	successorGroup.Supervisor = successor.Binding()
	scenario := &historicalInspectionMigrationScenario{fixture: fixture, legacyGroup: legacyGroup, successorGroup: successorGroup}
	if privateJournal {
		prepareInterruptedInspectionMigration(t, scenario, true)
		fixture.component.OwnClient(fixture.current, nil)
		assertConfigDriftPreparedJournal(t, fixture)
	} else {
		if err := inspectiongroup.PrepareGroupMigration(t.Context(), fixture.store, scenario.legacyGroup, scenario.successorGroup); err != nil {
			t.Fatal(err)
		}
		if pending, err := generationhistory.Pending(fixture.root); err != nil || pending {
			t.Fatalf("proposal-only window has a private migration journal: pending=%t err=%v", pending, err)
		}
	}
	return scenario
}

func TestInspectionMigrationUsesActivePredecessorAfterPathRelocation(t *testing.T) {
	scenario := newHistoricalInspectionMigrationScenario(t)
	fixture := scenario.fixture
	installation := filepath.Join(fixture.component.Base(), "relocated-A")
	client := filepath.Join(installation, "pueue")
	daemon := filepath.Join(installation, "pueued")
	fixture.pairFiles().Install(t, "A", client, daemon)
	options := fixture.component.SetupOptions(fixture.options)
	err := pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		if writeErr := os.WriteFile(scenario.configPath, scenario.config, 0o600); writeErr != nil {
			return writeErr
		}
		before := len(fixture.component.DaemonWaits())
		relocated, prepareErr := pueue.PreparePrivateForMigrationWithLock(ctx, client, daemon, fixture.root, options)
		fixture.component.OwnClient(relocated, prepareErr)
		fixture.component.OwnDaemonClients(relocated, before)
		if prepareErr != nil {
			return prepareErr
		}
		if prepareErr = fixture.current.Close(); prepareErr != nil {
			return errors.Join(prepareErr, relocated.Close())
		}
		fixture.current = relocated
		before = len(fixture.component.DaemonWaits())
		prepareErr = relocated.MigratePrivateSupervisorWithLock(ctx, fixture.root)
		fixture.component.OwnClient(relocated, prepareErr)
		fixture.component.OwnDaemonClients(relocated, before)
		if prepareErr != nil {
			return prepareErr
		}
		if prepareErr = os.WriteFile(scenario.configPath, scenario.changedConfig, 0o600); prepareErr != nil {
			return prepareErr
		}
		before = len(fixture.component.DaemonWaits())
		successor, prepareErr := migrationtarget.PrepareCurrentWithLock(ctx, fixture.root, fixture.dependencies().supervisorLookup(), options)
		fixture.component.OwnClient(successor, prepareErr)
		fixture.component.OwnDaemonClients(successor, before)
		if prepareErr != nil {
			return prepareErr
		}
		if prepareErr = relocated.Close(); prepareErr != nil {
			return errors.Join(prepareErr, successor.Close())
		}
		fixture.current = successor
		scenario.successorGroup.Supervisor = successor.Binding()
		before = len(fixture.component.DaemonWaits())
		migrationErr := supervisorgroup.MigrateInspectionGroup(ctx, fixture.store, successor, pueue.DefaultObservationTimeout, scenario.legacyGroup)
		fixture.component.OwnClient(successor, migrationErr)
		fixture.component.OwnDaemonClients(successor, before)
		return migrationErr
	})
	if err != nil {
		t.Fatalf("retained inspection head could not follow the actual private predecessor: %v", err)
	}
	complete, err := inspectiongroup.GroupMigrationComplete(t.Context(), fixture.store, scenario.legacyGroup, scenario.successorGroup)
	if err != nil || !complete {
		t.Fatalf("inspection edge was not committed after relocation: %t %v", complete, err)
	}
}

// A recorded private migration whose journal cannot be proven durable is a
// storage fault a retry repeats. Preparing its recorded target reports
// uncertain durability, never a pending transition or migration requirement,
// and the explicit retry finishes the recorded successor once the proof
// recovers. The target selection proves the journal first, so with the
// directory barrier unavailable that is the proof that fails.
func TestRecordedMigrationPreparationKeepsAFailedJournalProofUncertain(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a superuser opens an unreadable directory, so its barrier cannot be failed natively")
	}
	scenario := newHistoricalInspectionMigrationScenario(t)
	fixture := scenario.fixture
	prepareInterruptedInspectionMigration(t, scenario, false)
	status := `{"tasks":{},"groups":{"default":{"status":"Running","parallel_tasks":0},"delegation-inspection-` + fixture.store.RootID + `":{"status":"Running","parallel_tasks":1}}}`
	if err := os.WriteFile(fixture.statusPath, []byte(status), 0o600); err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(fixture.root, ".supervisor")
	journal := testfile.Read(t, filepath.Join(base, "migration.json"))
	info, err := os.Stat(base)
	if err != nil {
		t.Fatal(err)
	}
	// An unreadable directory cannot be opened for its barrier, while its
	// records stay readable by name.
	if err = os.Chmod(base, 0o300); err != nil {
		t.Fatal(err)
	}
	restore := func() {
		if chmodErr := os.Chmod(base, info.Mode().Perm()); chmodErr != nil {
			t.Error(chmodErr)
		}
	}
	t.Cleanup(restore)
	err = pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		options := componentfixture.PublicationOptions(t, fixture.root, fixture.component, fixture.options)
		client, prepareErr := migrationtarget.PrepareInspectionWithLock(ctx, fixture.store, scenario.legacyGroup, fixture.dependencies().supervisorLookup(), options)
		fixture.component.OwnClient(client, prepareErr)
		if client != nil {
			return errors.Join(errors.New("an unproven recorded target was prepared"), prepareErr)
		}
		return prepareErr
	})
	restore()
	var refusal *recoveryfault.PrivateRecoveryError
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) || errors.As(err, &refusal) {
		t.Fatalf("recorded target over an unproven journal = %v; want uncertain durability and no pending transition", err)
	}
	if got := testfile.Read(t, filepath.Join(base, "migration.json")); string(got) != string(journal) {
		t.Fatal("a failed journal proof changed the recorded migration")
	}

	deps := withSupervisorProbeRouting(t, fixture.dependencies(), fixture.component)
	result := supervisorMigrate(fixture.root, deps, statusfixture.MigrationResponse())
	if result.code != 0 || result.err != nil {
		t.Fatalf("explicit retry after the proof recovered = %v", result.err)
	}
	complete, err := inspectiongroup.GroupMigrationComplete(t.Context(), fixture.store, scenario.legacyGroup, scenario.successorGroup)
	if err != nil || !complete {
		t.Fatalf("recorded inspection edge was not completed: %t %v", complete, err)
	}
}

func TestExplicitMigrationBusyPreservesSelectedInspectionSuccessor(t *testing.T) {
	scenario := newHistoricalInspectionMigrationScenario(t)
	fixture := scenario.fixture
	prepareInterruptedInspectionMigration(t, scenario, false)
	groupmigration.RequireSelected(t, fixture.root, fixture.store, scenario.successorGroup.Supervisor)
}
