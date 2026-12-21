package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	admissionterminal "github.com/hishamkaram/delegation-layer/internal/admission/terminal"
	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissionsupervisorfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/terminalfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/collectionview"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/custody"
	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/maintenancewake"
	wakefixture "github.com/hishamkaram/delegation-layer/internal/app/maintenancewake/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/custodybarrier"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/custodycase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/handofflaunch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalcommand"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/linkfault"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/stagedadmission"
	statusfixture "github.com/hishamkaram/delegation-layer/internal/app/testsupport/supervisorfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskfiles"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	taskcollection "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/collection"
)

// guardianDependencies is a guardian's normalized composition with this recorder as
// its maintenance launcher and a captured launch scope.
func guardianDependencies(l *handofflaunch.Recorder) Dependencies {
	return Dependencies{
		Environment:       handofflaunch.Captured(),
		SupervisorOptions: l.Options(),
	}
}

// TestGuardianCustodyFaultPersistsPrivateFullWake: a private run's release
// fault persists a full wake before the guardian returns, on both the ordinary
// and the inspection return path, and never changes the guardian's result. The
// paths diverge by design: an ordinary private run hands its custody to one
// launched maintenance owner, while an inspection run keeps its direct release
// and launches nothing. An external run's fault creates no private queue state.
func TestGuardianCustodyFaultPersistsPrivateFullWake(t *testing.T) {
	for _, inspectionRun := range []bool{false, true} {
		for _, private := range []bool{false, true} {
			run := custodycase.New(t, lifetimerecord.LifetimeTerminationCompleted, private)
			restore := custodyfixture.MovePool(t, run.Registration.CustodyPlacement)
			launches := &handofflaunch.Recorder{}
			run.Complete(t, inspectionRun, run.Task, guardianRuntime(guardianDependencies(launches)))
			restore()
			if !custodyfixture.Pending(t, run.Registration) {
				t.Fatal("a missing pool was treated as released")
			}
			if private {
				wakefixture.RequireFull(t, run.Root(), wakefixture.Wake{})
			} else if _, statErr := os.Lstat(filepath.Join(run.Root(), ".supervisor")); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("an external release fault created private queue state: %v", statErr)
			}
			if private && !inspectionRun {
				launches.RequireOnce(t, run.Root())
			} else {
				launches.RequireNone(t)
			}
		}
	}
}

// TestGuardianDirectCustodyReleaseRemainsForInspectionAndExternalRuns: an
// inspection run and an external run release a closed lifetime's custody
// themselves, as before, and never request or launch a maintenance owner.
func TestGuardianDirectCustodyReleaseRemainsForInspectionAndExternalRuns(t *testing.T) {
	for _, path := range []struct {
		inspectionRun, private bool
	}{{true, true}, {false, false}, {true, false}} {
		run := custodycase.New(t, lifetimerecord.LifetimeTerminationCompleted, path.private)
		launches := &handofflaunch.Recorder{}
		before := wakefixture.Read(t, run.Root())
		run.Complete(t, path.inspectionRun, run.Task, guardianRuntime(guardianDependencies(launches)))
		if custodyfixture.Pending(t, run.Registration) {
			t.Fatalf("%+v run did not release its closed custody directly", path)
		}
		wakefixture.RequireUnchanged(t, run.Root(), before, "a direct release")
		launches.RequireNone(t)
	}
}

// TestPrivateCollectRequestsMaintenanceForRetainedEndedRow: collect publishes
// the outcome of a private task whose exact ended row is still present. The
// public command keeps its result, sends no queue mutation, and turns the
// read-only exact match into a new runnable full generation even after a
// failed full pass, so the remaining row is not stranded.
func TestPrivateCollectRequestsMaintenanceForRetainedEndedRow(t *testing.T) {
	fixture := newRebootFixture(t, sealedRebootSetup())
	before := wakefixture.FailedPass(t, fixture.root, 3)
	testfile.Write(t, fixture.commandLog, nil)
	// The fixture predicate is in the default registry, as for any sealed task.
	result := collect(Arguments{Values: commandinput.Values{Root: fixture.root, TaskID: fixture.req.TaskID}}, storeDependencies{supervisorOptions: fixture.options})
	if result.code != 0 || result.response.Publication != task.PublicationCommitted.String() || result.response.Outcome == nil {
		t.Fatalf("collect = code %d err=%v %+v, want the committed outcome", result.code, result.err, result.response)
	}
	wakefixture.RequireFull(t, fixture.root, before)
	commands := string(testfile.Read(t, fixture.commandLog))
	for _, mutation := range []string{"remove", "kill", "shutdown", "add", "enqueue"} {
		if strings.Contains(commands, mutation) {
			t.Fatalf("public collect sent queue mutation %q: %s", mutation, commands)
		}
	}
}

// TestOrdinaryPrivateGuardianHandsCustodyToLaunchedOwner: an ordinary private
// guardian with a closed lifetime removes no view. Its full wake is durable
// before it launches one owner with the normalized executable, its root and
// its captured scope. That owner alone, with no terminal callback, releases
// the exact recorded pool and drains the wake.
func TestOrdinaryPrivateGuardianHandsCustodyToLaunchedOwner(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	terminalfixture.NewSupervisorWithEnvironment(t, store)
	taskID := strings.Repeat("d", 32)
	run := custodycase.NewPrivate(t, store, taskID, lifetimerecord.LifetimeTerminationCompleted)
	registration := run.Registration
	before := wakefixture.Read(t, store.Root)
	launches := handofflaunch.New(func() {
		wakefixture.RequireFull(t, store.Root, before)
		if !custodyfixture.Pending(t, registration) {
			t.Error("the guardian removed views before its handoff")
		}
	}, nil)
	run.Complete(t, false, run.Task, guardianRuntime(guardianDependencies(launches)))
	launchedRoot := launches.RequireOnce(t, store.Root)
	if !custodyfixture.Pending(t, registration) {
		t.Fatal("the guardian released custody directly")
	}
	wakefixture.RequireFull(t, store.Root, before)

	owner := terminalEventMaintenanceDependencies(nil, nil)
	if err := runQueueMaintenance(runnerargs.Values{Root: launchedRoot}, owner); err != nil {
		t.Fatal(err)
	}
	if custodyfixture.Pending(t, registration) {
		t.Fatal("the launched owner did not release the exact recorded pool")
	}
	if wake := wakefixture.Read(t, store.Root); wake.Attempted != wake.Requested {
		t.Fatalf("the launched owner left a runnable wake: %+v", wake)
	}
}

// TestOrdinaryPrivateGuardianHandoffNeverReleasesDirectly: an ordinary private
// guardian never falls back to a direct release. Pending closure and released
// custody request nothing; a wake publication fault launches nothing; a launch
// fault or a missing launcher keeps the committed wake for a later owner.
func TestOrdinaryPrivateGuardianHandoffNeverReleasesDirectly(t *testing.T) {
	for _, row := range []struct {
		name          string
		cause         string
		prepare       func(*testing.T, custodycase.Turn, *handofflaunch.Recorder, *Dependencies)
		pending, wake bool
		launched      bool
	}{
		{name: "closure pending", cause: custodyfixture.LifetimeOpen, pending: true},
		{name: "already released", cause: lifetimerecord.LifetimeTerminationCompleted, prepare: func(t *testing.T, run custodycase.Turn, _ *handofflaunch.Recorder, _ *Dependencies) {
			if err := custody.Release(t.Context(), run.Task, nil); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "wake publication fault", cause: lifetimerecord.LifetimeTerminationCompleted, pending: true, prepare: func(t *testing.T, run custodycase.Turn, _ *handofflaunch.Recorder, _ *Dependencies) {
			wakefixture.FailedPass(t, run.Root(), ^uint64(0))
		}},
		{name: "launch fault", cause: lifetimerecord.LifetimeTerminationCompleted, pending: true, wake: true, launched: true, prepare: func(_ *testing.T, _ custodycase.Turn, launches *handofflaunch.Recorder, _ *Dependencies) {
			launches.Refuse(errors.New("launch refused"))
		}},
		{name: "missing launcher", cause: lifetimerecord.LifetimeTerminationCompleted, pending: true, wake: true, prepare: func(_ *testing.T, _ custodycase.Turn, _ *handofflaunch.Recorder, deps *Dependencies) {
			deps.SupervisorOptions.PrivateMaintenanceLauncher = nil
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			run := custodycase.New(t, row.cause, true)
			launches := &handofflaunch.Recorder{}
			deps := guardianDependencies(launches)
			if row.prepare != nil {
				row.prepare(t, run, launches, &deps)
			}
			before := wakefixture.Read(t, run.Root())
			run.Complete(t, false, run.Task, guardianRuntime(deps))
			if pending := custodyfixture.Pending(t, run.Registration); pending != row.pending {
				t.Fatalf("custody pending = %t, want %t", pending, row.pending)
			}
			if row.launched {
				launches.RequireOnce(t, run.Root())
			} else {
				launches.RequireNone(t)
			}
			if !row.wake {
				wakefixture.RequireUnchanged(t, run.Root(), before, "the guardian")
				return
			}
			wakefixture.RequireFull(t, run.Root(), before)
			custodycase.RunOwner(t, run.Root())
			if custodyfixture.Pending(t, run.Registration) {
				t.Fatal("a later owner did not recover the retained wake's custody")
			}
		})
	}
}

// TestGuardianWithoutClosureRequestsNoCustodyHandoff: a run without closure
// records, such as a workspace operation, neither releases, requests nor
// launches anything for custody.
func TestGuardianWithoutClosureRequestsNoCustodyHandoff(t *testing.T) {
	run := custodycase.New(t, lifetimerecord.LifetimeTerminationCompleted, true)
	launches := &handofflaunch.Recorder{}
	run.Complete(t, false, nil, guardianRuntime(guardianDependencies(launches)))
	if !custodyfixture.Pending(t, run.Registration) {
		t.Fatal("a run without closure records released custody")
	}
	wakefixture.RequireUnchanged(t, run.Root(), wakefixture.Wake{}, "a run without closure records")
	launches.RequireNone(t)
}

// A collect whose outcome publication was not proven requests no maintenance
// for the ended row that outcome would make removable; the retried collect
// proves the outcome and then requests it.
func TestPrivateCollectWithUnprovenOutcomeRequestsNoRowMaintenance(t *testing.T) {
	fixture := newRebootFixture(t, sealedRebootSetup())
	before := wakefixture.FailedPass(t, fixture.root, 3)
	deps := storeDependencies{supervisorOptions: fixture.options}
	store, err := openStoreContext(t.Context(), fixture.root, deps, false)
	if err != nil {
		t.Fatal(err)
	}
	td, err := store.OpenTask(fixture.req.TaskID)
	if err != nil {
		t.Fatal(errors.Join(err, store.Close()))
	}
	fault := &linkfault.Outcome{}
	store.SetFaultInjector(fault)
	_, collectErr := taskcollection.CollectContext(t.Context(), fixture.root, td, deps.collectionOptions(0))
	store.SetFaultInjector(nil)
	if !errors.Is(collectErr, prooferr.ErrUncertainDurability) || fault.Calls() == 0 {
		t.Fatal(errors.Join(errors.New("collect did not stop on the unproven outcome publication"), collectErr, td.Close(), store.Close()))
	}
	var deferred []error
	maintenancewake.Report(t.Context(), maintenancewake.NewObserver(fixture.root, deps.supervisorOptions, deps.supervisorLookup, collectErr), td, func(err error) { deferred = append(deferred, err) })
	if err = errors.Join(td.Close(), store.Close()); err != nil {
		t.Fatal(err)
	}
	if len(deferred) != 0 {
		t.Fatalf("unproven collect observation reported %v", deferred)
	}
	wakefixture.RequireUnchanged(t, fixture.root, before, "a collect with an unproven outcome")

	result := collect(Arguments{Values: commandinput.Values{Root: fixture.root, TaskID: fixture.req.TaskID}}, deps)
	if result.code != 0 || result.response.Publication != task.PublicationCommitted.String() || result.response.Outcome == nil {
		t.Fatalf("retried collect = code %d err=%v %+v, want the committed outcome", result.code, result.err, result.response)
	}
	wakefixture.RequireFull(t, fixture.root, before)
}

// TestElectedOwnerReleasesInspectionCustodyBeforeSamePassRemoval drives the
// production terminal callback and elected owner against a published private
// supervisor. A missing recorded pool fails the custody phase and the real
// row authorizer keeps the row; once the pool is back, the same pass releases
// the exact recorded pool and that release authorizes the row's removal.
func TestElectedOwnerReleasesInspectionCustodyBeforeSamePassRemoval(t *testing.T) {
	f := custodycase.NewInspection(t)
	restore := custodyfixture.MovePool(t, f.Registration.CustodyPlacement)
	runTerminalEventMaintenanceForTest(t, f.Store, f.ID, nil, nil)
	restore()
	f.RequireRowRetained(t)
	runTerminalEventMaintenanceForTest(t, f.Store, f.ID, nil, nil)
	f.RequireReleasedAndRemoved(t)
}

// startBlockedCustodyOwner runs the real elected owner with the canonical
// custody releaser wrapped by the owner's barrier. The saved releaser runs
// unchanged once the barrier opens.
func startBlockedCustodyOwner(t *testing.T, root string) *custodybarrier.Owner {
	t.Helper()
	deps := terminalEventMaintenanceDependencies(nil, nil)
	owner := custodybarrier.Install(&deps.SupervisorOptions)
	if err := pueue.RequestPrivateQueueMaintenance(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	owner.Start(t, func() error {
		return runQueueMaintenance(runnerargs.Values{Root: root}, deps)
	})
	return owner
}

// TestBlockedCustodyPhaseHoldsNoApplicationLease: while the real elected
// owner's canonical custody release of a closed ordinary task is held inside
// the custody phase, public status and collect answer, bootstrap EX is
// granted, and the public path neither reclaims nor removes anything. Opening
// the barrier lets the owner release the exact recorded pool. This proves the
// application holds no lease across a blocked custody operation; it does not
// reproduce a kernel filesystem stall.
func TestBlockedCustodyPhaseHoldsNoApplicationLease(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	var enqueues atomic.Int32
	supervisor, _, _ := admissionsupervisorfixture.NewTerminalEventInspectionSupervisorWithObserver(t, store, admissionterminal.TerminalEvidence{}, nil, func(event queueprotocol.CommandEvent) {
		if event.Stage == "entry" && slices.Contains(event.Argv, "enqueue") && !slices.Contains(event.Argv, "--help") {
			enqueues.Add(1)
		}
	})
	taskID := strings.Repeat("d", 32)
	_, registration := custodyfixture.NewPlaced(t, store, taskID, supervisorroot.ConfigPath(store.Root), lifetimerecord.LifetimeTerminationCompleted)
	staged, meta := stagedadmission.New(t, store, supervisor.Binding())
	if err := supervisorscheduling.EnsureAdmissionSchedulingContext(t.Context(), store.Root, supervisor); err != nil {
		t.Fatal(err)
	}
	owner := startBlockedCustodyOwner(t, store.Root)

	// A staged ordinary submission crosses the queue identity boundary: add,
	// durable receipt commit, then enqueue of that exact row.
	custodybarrier.RequireReturns(t, owner, "staged submission", func() error {
		return stagedadmission.Require(staged, meta, supervisor, &enqueues)
	})

	// A closed lifetime without a seal is an interruption: status observes it
	// successfully and collect reports the canonical interruption failure.
	custodybarrier.RequireReturns(t, owner, "status", func() error {
		result := custodyObservationCommands()["status"](store, taskID)
		if result.code != 0 || result.err != nil || result.response.TaskID != taskID {
			return fmt.Errorf("status = code %d task=%q: %w", result.code, result.response.TaskID, result.err)
		}
		return nil
	})
	custodybarrier.RequireReturns(t, owner, "collect", func() error {
		result := custodyObservationCommands()["collect"](store, taskID)
		if result.code != 1 || !errors.Is(result.err, collectionview.ErrTaskInterrupted) {
			return fmt.Errorf("collect = code %d: %w", result.code, result.err)
		}
		return nil
	})
	custodybarrier.RequireReturns(t, owner, "bootstrap EX", func() error {
		ctx, cancel := context.WithTimeout(context.Background(), custodyfixture.Watchdog)
		defer cancel()
		return pueue.WithBootstrapLockContext(ctx, store.Root, func(context.Context) error { return nil })
	})
	if !custodyfixture.Pending(t, registration) {
		t.Fatal("a public observer reclaimed custody while the owner held it")
	}

	if err := owner.Close(); err != nil {
		t.Fatalf("elected owner: %v", err)
	}
	if custodyfixture.Pending(t, registration) {
		t.Fatal("the elected owner did not release the exact recorded pool")
	}
}

// TestGuardianCustodyFaultSurvivesFullMigrationUntilFullMaintenance composes
// the guardian, a full explicit supervisor migration and the elected owner on
// one historical root. The guardian's release fault on the predecessor's
// ended inspection persists a full wake. Migration succeeds while the pool is
// unavailable, completes the successor and the inspection edge, preserves the
// row and rewrites no inspection record. With the same pool restored, the
// successor's full maintenance releases the exact recorded pool and
// dispatches the authorized removal. The fixture client only records the
// remove command; it does not delete the row from its status file.
func TestGuardianCustodyFaultSurvivesFullMigrationUntilFullMaintenance(t *testing.T) {
	t.Parallel()
	scenario := newHistoricalInspectionMigrationScenario(t)
	fixture := scenario.fixture
	fixture.options = historicalqueue.WithCleanup(fixture.options)
	operation, job := admissioncleanupfixture.NewTerminalInspectionCleanupOperationForTask(t, fixture.store, fixture.predecessorClient, inspectioncontract.ResultEligible, true, strings.Repeat("b", 32), 7)
	registration := custodyfixture.RecordLifetimeUntil(t, operation, custodyfixture.NewPlacement(t), lifetimerecord.LifetimeTerminationCompleted, operation.Deadline())
	custodyfixture.BindView(t, registration)
	historicalqueue.WriteTerminalStatus(t, fixture.statusPath, job)
	// Migration prepares the independent legacy worker observation before its
	// assessment. Establish that canonical DATA before freezing inspection bytes.
	historicalqueue.PrepareTerminalEvidence(t, fixture.root, fixture.store, fixture.predecessor, operation, job)
	closeHistoricalMigrationGhostTaskData(t, fixture)
	records := taskfiles.Snapshot(t, filepath.Join(fixture.root, "inspections"))

	before := wakefixture.Read(t, fixture.root)
	restore := custodyfixture.MovePool(t, registration.CustodyPlacement)
	maintenancewake.ReleaseGuardian(fixture.root, operation, true)
	wakefixture.RequireFull(t, fixture.root, before)
	testfile.Write(t, fixture.commandLog, nil)
	result := supervisorMigrate(fixture.root, withSupervisorProbeRouting(t, fixture.dependencies(), fixture.component), statusfixture.MigrationResponse())
	if result.code != 0 || result.err != nil {
		t.Fatalf("full migration with an unavailable custody pool = code %d err=%v", result.code, result.err)
	}
	active, found, err := bindingrecord.Read(fixture.root)
	if err != nil || !found || supervisorref.SameSupervisorIdentity(active, fixture.predecessor) {
		t.Fatalf("migration did not publish a successor: %+v found=%t err=%v", active, found, err)
	}
	if complete, completeErr := generationhistory.Complete(fixture.root, active); completeErr != nil || !complete {
		t.Fatalf("successor history = %t %v", complete, completeErr)
	}
	successorGroup := scenario.legacyGroup
	successorGroup.Supervisor = active
	if complete, edgeErr := inspectiongroup.GroupMigrationComplete(t.Context(), fixture.store, scenario.legacyGroup, successorGroup); edgeErr != nil || !complete {
		t.Fatalf("inspection migration edge = %t %v", complete, edgeErr)
	}
	if removes := historicalcommand.Count(t, fixture.commandLog, "remove"); removes != 0 {
		t.Fatalf("migration dispatched %d removals of the preserved row", removes)
	}
	taskfiles.RequireUnchanged(t, records)
	restore()
	if !custodyfixture.Pending(t, registration) {
		t.Fatal("migration released custody from an unavailable pool")
	}

	deps := fixture.dependencies().normalized()
	if err = runQueueMaintenance(runnerargs.Values{Root: fixture.root}, deps); err != nil {
		t.Fatal(err)
	}
	if custodyfixture.Pending(t, registration) {
		t.Fatal("full maintenance did not release the exact recorded pool")
	}
	if removes := historicalcommand.Count(t, fixture.commandLog, "remove"); removes != 1 {
		t.Fatalf("full maintenance dispatched %d removals, want the one authorized row", removes)
	}
}
