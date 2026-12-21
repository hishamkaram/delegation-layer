package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	custodyfixture "github.com/hishamkaram/delegation-layer/internal/app/custody/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/routingcleanup"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefault"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/scheduleproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulequeue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/settlementcase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	scheduleoccurrence "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/occurrence"
	schedulerequest "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/request"
	schedulerruntime "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/filelease"
	tasksuperroute "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/supervisorwait"
	tasktaskstatus "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskstatus"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

func schedulerObservationFixture(store *taskdir.Store) schedulerTasks {
	deps := Dependencies{PredicateRegistry: predicate.Default, Environment: []string{}}.normalized()
	deps.SupervisorOptions.WaitForPendingClose = true
	return schedulerTasks{root: store.Root, rootID: store.RootID, dependencies: deps, routing: deps.infrastructureRouting()}
}

func TestSchedulerObservationReleasesCancelledSubmittedNeverLaunchedTask(t *testing.T) {
	store, td := schedulequeue.Submitted(t)
	tasks := schedulerObservationFixture(store)
	id := strings.Repeat("d", 32)
	request, err := td.PrepareStop(id, "user", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(request.Consume(), request.Release()); err != nil {
		t.Fatal(err)
	}
	assertSchedulerMissingQueueUnlaunched(t, store, td, tasks)
	state, err := tasks.Observe(td.TaskID)
	if !supervisorwait.UncertainOnly(err) || state.Release == nil || state.Release.Kind != scheduleoccurrence.ReleaseClosed {
		t.Fatalf("cancelled submitted task remained reserved: %+v, %v", state, err)
	}
	stop, err := td.ReadStopRequest(id)
	if err != nil {
		t.Fatal(err)
	}
	data, err := controlrecord.MarshalCanonical(stop)
	if err != nil || state.Release.Ref != taskdigest.ComputeSHA256(data) {
		t.Fatalf("release does not reference validated refusal: %+v, %v", state, err)
	}
	if state.Observation.Publication != task.PublicationUnknown || state.Observation.OutcomeSHA256 != "" {
		t.Fatalf("never-started task fabricated publication: %+v", state)
	}
	if _, err = guardianclosure.ReadClosureProof(t.Context(), td); !errors.Is(err, guardianclosure.ErrProofPending) {
		t.Fatalf("refusal fabricated native termination: %v", err)
	}
}

func assertSchedulerMissingQueueUnlaunched(t *testing.T, store *taskdir.Store, td *taskdir.TaskDir, tasks schedulerTasks) {
	t.Helper()
	observed, statusErr := tasktaskstatus.Status(store, td, observationSupervisorOptions(tasks.dependencies.supervisorControlScope(), tasks.dependencies.supervisorLookup(), tasks.dependencies.infrastructureRouting()), "", tasks.dependencies.Catalog)
	if statusErr == nil || !supervisorwait.UncertainOnly(statusErr) || !observed.ControlObservation || observed.Admission != task.AdmissionUnknown || observed.Pending != "" {
		t.Fatalf("missing-row Status classification: %+v, %v", observed, statusErr)
	}
	proven, err := td.ProveUnlaunchedTaskContext(t.Context())
	if err != nil || !proven {
		t.Fatalf("fixture lacks existing complete never-launched proof: %t, %v", proven, err)
	}
}

func TestSchedulerObservationDistinguishesWholeAbsenceFromPartialTask(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	tasks := schedulerObservationFixture(store)
	id := strings.Repeat("e", 32)
	state, err := tasks.Observe(id)
	if err != nil || state.Release == nil || state.Release.Kind != scheduleoccurrence.ReleaseNotCreated || state.Release.Ref != "task_absent" {
		t.Fatalf("whole absence was not proven: %+v, %v", state, err)
	}
	if mkdirErr := os.Mkdir(filepath.Join(store.Root, "tasks", id), 0o700); mkdirErr != nil {
		t.Fatal(mkdirErr)
	}
	state, err = tasks.Observe(id)
	if err == nil || state.Release != nil {
		t.Fatalf("partial task was released: %+v, %v", state, err)
	}
	if !state.Observation.ObservedAt.IsZero() {
		t.Fatal("failed evidence read may overwrite the last validated observation")
	}
}

func TestSchedulerObservationFencesPreparedNeverStartedTask(t *testing.T) {
	store, td, request := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	tasks := schedulerObservationFixture(store)
	state, err := tasks.Observe(request.TaskID)
	if err != nil || state.Release == nil || state.Release.Kind != scheduleoccurrence.ReleaseClosed {
		t.Fatalf("prepared unsubmitted task did not close admission: %+v, %v", state, err)
	}
	if validationErr := scheduleoccurrence.ValidateRelease(*state.Release); validationErr != nil {
		t.Fatal(validationErr)
	}
	refused, err := td.TaskLaunchRefusedContext(t.Context())
	if err != nil || !refused {
		t.Fatalf("later launch is not durably refused: %t, %v", refused, err)
	}
	if _, proofErr := guardianclosure.ReadClosureProof(t.Context(), td); !errors.Is(proofErr, guardianclosure.ErrProofPending) {
		t.Fatalf("never-started refusal fabricated native closure: %v", proofErr)
	}
	again, err := tasks.Observe(request.TaskID)
	if err != nil || again.Release == nil || again.Release.Ref != state.Release.Ref {
		t.Fatalf("refusal reference changed: %+v, %v", again, err)
	}
}

func TestSchedulerObservationDoesNotReleaseForPublicationAlone(t *testing.T) {
	store, td, request := lifecyclefixture.NewAppTestTask(t, true)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	if _, cleanupErr, collectErr := td.Collect(predicateref.FixturePredicateRef()); collectErr != nil || cleanupErr != nil {
		t.Fatal(errors.Join(collectErr, cleanupErr))
	}
	state, err := schedulerObservationFixture(store).Observe(request.TaskID)
	if err != nil || state.Release != nil || state.Observation.Publication != task.PublicationCommitted {
		t.Fatalf("publication was confused with native closure: %+v, %v", state, err)
	}
	data, err := os.ReadFile(filepath.Join(td.Dir, "outcome.json"))
	if err != nil {
		t.Fatal(err)
	}
	if state.Observation.OutcomeSHA256 != taskdigest.ComputeSHA256(data) {
		t.Fatal("observation does not reference the actual validated outcome file")
	}
}

func TestSchedulerObservationCollectsSealedResultAtProvenClosure(t *testing.T) {
	store, td, request := lifecyclefixture.NewAppTestTask(t, true)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	custodyfixture.RecordLifetime(t, td, nil, lifetimerecord.LifetimeTerminationCompleted)
	state, err := schedulerObservationFixture(store).Observe(request.TaskID)
	if err != nil || state.Release == nil || state.Observation.Publication != task.PublicationCommitted || state.Observation.OutcomeSHA256 == "" {
		t.Fatalf("closed sealed task was not collected: %+v, %v", state, err)
	}
	outcome, err := td.OutcomeReference()
	if err != nil || state.Observation.OutcomeSHA256 != outcome {
		t.Fatalf("observation does not match published winner: %+v, %q, %v", state, outcome, err)
	}
}

func TestSchedulerObservationRejectsChangedRootIdentity(t *testing.T) {
	store, td, request := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	tasks := schedulerObservationFixture(store)
	tasks.rootID = strings.Repeat("0", 32)
	state, err := tasks.Observe(request.TaskID)
	if !errors.Is(err, taskfault.ErrIdentityMismatch) || state.Release != nil {
		t.Fatalf("scheduler accepted another state root: %+v, %v", state, err)
	}
}

func TestOperatorDispositionDoesNotReleaseSchedulerOccurrence(t *testing.T) {
	store, td := settlementcase.Observed(t)
	tasks := schedulerObservationFixture(store)
	state, err := tasks.Observe(td.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if state.Release != nil || state.Observation.Publication.Terminal() || state.Observation.Liveness == task.LivenessEnded {
		t.Fatalf("administrative permission released occurrence: %+v", state)
	}
}

func TestSchedulerDispatchRetainsCleanupBeforeAnyObservation(t *testing.T) {
	fixture := newTeamsScheduleFixture(t)
	fixture.create(t)
	fixture.persistTasks(t)
	binding := schedulequeue.PrivateBinding(t, fixture.state)
	tasks := fixture.tasks()
	tasks.arguments.PueueConfig = ""
	tasks.dependencies.Environment = []string{}
	tasks.dependencies.InitialSupervisorExecutable = binding.ClientExecutable
	routing := &routingcleanup.Retained{}
	tasks.routing = routing
	id := strings.Repeat("b", 32)
	definition := fixture.claim(t, id)
	t.Cleanup(func() { routing.Close(t) })
	state, dispatchErr := tasks.Dispatch(schedulerruntime.DispatchRequest{TaskID: id, Definition: definition})
	routing.RequirePreparation(t, dispatchErr)
	if !state.Observation.ObservedAt.IsZero() || state.Release != nil {
		t.Fatalf("scheduler observed again after unresolved dispatch cleanup: %+v", state)
	}
	routing.RequireDispatchCustody(t, dispatchErr)
	if _, statErr := os.Lstat(fixture.providerMarker); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("refused dispatch launched provider: %v", statErr)
	}
}

func TestSchedulerObserveRetainsActualRoutedStoreAndStopsAdmission(t *testing.T) {
	store, td, binding := schedulequeue.Private(t)
	routing := &routingcleanup.Retained{}
	t.Cleanup(func() { routing.Close(t) })
	tasks := schedulerObservationFixture(store)
	tasks.dependencies.InitialSupervisorExecutable = binding.ClientExecutable
	tasks.routing = routing
	_, observationErr := tasks.Observe(td.TaskID)
	routing.RequireRoutedStore(t, store, observationErr)
	if !errors.Is(observationErr, runfailure.ErrTaskCleanupUnresolved) || !errors.Is(observationErr, os.ErrPermission) {
		t.Fatalf("actual observation lost fatal cleanup and original cause: %v", observationErr)
	}
}

// The fault is installed on the production Store after real Status, at the
// adapter's next boundary. Collection, publication and the post-read all use
// that same Store; no synthetic collection result substitutes for its verdict.
func TestSchedulerClosureCollectionFaultRequiresValidatedReread(t *testing.T) {
	for _, phase := range []string{"absent", "matching", "unreadable"} {
		t.Run(phase, func(t *testing.T) {
			store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
			t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
			custodyfixture.RecordLifetime(t, td, nil, lifetimerecord.LifetimeTerminationCompleted)
			tasks := schedulerObservationFixture(store)
			observed, err := tasktaskstatus.Status(store, td, tasksuperroute.SupervisorOptions{}, "", tasks.dependencies.Catalog)
			if err != nil {
				t.Fatal(err)
			}
			injected := errors.New("injected outcome publication failure")
			fault := schedulefault.Publication(phase, filepath.Join(td.Dir, "outcome.json"), injected)
			store.SetFaultInjector(fault)
			state, err := tasks.observer().Resolve(td, observed, nil)
			if !errors.Is(err, injected) || fault.Calls() != 1 {
				t.Fatalf("collection was lost or retried: calls=%d state=%+v err=%v", fault.Calls(), state, err)
			}
			scheduleproof.CollectionFault(t, td, phase, state.Observation, state.Release)
		})
	}
}

// A collection at closure whose publication fails its proof ends the pass:
// the scheduler does not recover the visible winner from a fallback
// inspection, so nothing is recorded or released beside the uncertainty. A
// later observation records the winner.
func TestSchedulerClosureStopsOnAnUnprovenPublication(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	custodyfixture.RecordLifetime(t, td, nil, lifetimerecord.LifetimeTerminationCompleted)
	tasks := schedulerObservationFixture(store)
	observed, err := tasktaskstatus.Status(store, td, tasksuperroute.SupervisorOptions{}, "", tasks.dependencies.Catalog)
	if err != nil {
		t.Fatal(err)
	}
	fault := schedulefault.PostLink(filepath.Join(td.Dir, "outcome.json"))
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	state, err := tasks.observer().Resolve(td, observed, nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || fault.Refused() != 1 || state.Release != nil || !state.Observation.ObservedAt.IsZero() {
		t.Fatalf("closure over an unproven publication = %+v, %v after %d refused barriers; want uncertain durability and nothing to record", state, err, fault.Refused())
	}
	store.SetFaultInjector(nil)
	observed, err = tasktaskstatus.Status(store, td, tasksuperroute.SupervisorOptions{}, "", tasks.dependencies.Catalog)
	if err != nil {
		t.Fatal(err)
	}
	state, err = tasks.observer().Resolve(td, observed, nil)
	if err != nil || state.Release == nil || state.Observation.Publication != task.PublicationCommitted || state.Observation.OutcomeSHA256 == "" {
		t.Fatalf("later observation = %+v, %v; want the committed winner released", state, err)
	}
}

func TestSchedulerClosureCollectionBusyRetainsValidatedRelease(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	custodyfixture.RecordLifetime(t, td, nil, lifetimerecord.LifetimeTerminationCompleted)
	lock, err := filelease.OpenLockFile(filepath.Join(td.Dir, ".run.lock"), filelease.LockLevelRun)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := lock.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = lock.LockEX(t.Context()); err != nil {
		t.Fatal(err)
	}
	state, err := schedulerObservationFixture(store).Observe(td.TaskID)
	if err != nil || state.Release == nil || state.Observation.Publication != task.PublicationPending || state.Observation.FaultCode != "collection_pending" {
		t.Fatalf("busy collection lost independently valid closure: %+v %v", state, err)
	}
	if _, err = os.Stat(filepath.Join(td.Dir, "outcome.json")); !os.IsNotExist(err) {
		t.Fatalf("busy collection fabricated a winner: %v", err)
	}
}

func TestSchedulerObservationRetainsCancelledTaskOnJoinedLocalFault(t *testing.T) {
	store, td := schedulequeue.Submitted(t)
	tasks := schedulerObservationFixture(store)
	permit, err := td.PrepareStop("dddddddddddddddddddddddddddddddd", "user", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(permit.Consume(), permit.Release()); err != nil {
		t.Fatal(err)
	}
	testfile.Write(t, filepath.Join(td.Dir, "stop", "dddddddddddddddddddddddddddddddd.request.json"), []byte("{}"))
	observed, statusErr := tasktaskstatus.Status(store, td, observationSupervisorOptions(tasks.dependencies.supervisorControlScope(), tasks.dependencies.supervisorLookup(), tasks.dependencies.infrastructureRouting()), "", tasks.dependencies.Catalog)
	if !observed.ControlObservation || !errors.Is(statusErr, queueprotocol.ErrUnknown) || supervisorwait.UncertainOnly(statusErr) {
		t.Fatalf("fixture did not join its local fault to queue uncertainty: %+v %v", observed, statusErr)
	}
	state, err := tasks.Observe(td.TaskID)
	if err == nil || state.Release != nil || !state.Observation.ObservedAt.IsZero() {
		t.Fatalf("joined local fault was suppressed: %+v %v", state, err)
	}
}

func TestSchedulerObservationDoesNotFenceSubmittedTaskFromMissingQueue(t *testing.T) {
	store, td := schedulequeue.Submitted(t)
	tasks := schedulerObservationFixture(store)
	state, err := tasks.Observe(td.TaskID)
	if !supervisorwait.UncertainOnly(err) || state.Release != nil || !state.Observation.ObservedAt.IsZero() {
		t.Fatalf("missing queue row released or replaced valid prior facts: %+v %v", state, err)
	}
	refused, err := td.TaskLaunchRefusedContext(t.Context())
	if err != nil || refused {
		t.Fatalf("uncertainty created an automatic refusal: %t %v", refused, err)
	}
}

func TestSchedulerObservationSeparatesClosureFromPublication(t *testing.T) {
	for _, evidence := range []string{"open lifetime", "invalid closure", "closed interruption"} {
		t.Run(evidence, func(t *testing.T) {
			sealed := evidence != "closed interruption"
			store, td, _ := lifecyclefixture.NewAppTestTask(t, sealed)
			t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
			cause := lifetimerecord.LifetimeTerminationCompleted
			if evidence == "open lifetime" {
				cause = custodyfixture.LifetimeOpen
			}
			custodyfixture.RecordLifetime(t, td, nil, cause)
			if evidence == "invalid closure" {
				testfile.Write(t, filepath.Join(td.Dir, "lifetime", "terminated.json"), []byte("{}"))
			}
			state, err := schedulerObservationFixture(store).Observe(td.TaskID)
			scheduleproof.ClosurePublication(t, evidence, state.Observation, state.Release, err)
			if _, err = os.Lstat(filepath.Join(td.Dir, "outcome.json")); !os.IsNotExist(err) {
				t.Fatalf("unexpected result publication: %v", err)
			}
		})
	}
}

func TestSchedulerClosureDoesNotCollectExistingWinnerAgain(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	custodyfixture.RecordLifetime(t, td, nil, lifetimerecord.LifetimeTerminationCompleted)
	if _, cleanupErr, err := td.Collect(predicateref.FixturePredicateRef()); errors.Join(cleanupErr, err) != nil {
		t.Fatal(errors.Join(cleanupErr, err))
	}
	tasks := schedulerObservationFixture(store)
	observed, err := tasktaskstatus.Status(store, td, tasksuperroute.SupervisorOptions{}, "", tasks.dependencies.Catalog)
	if err != nil {
		t.Fatal(err)
	}
	fault := schedulefault.Publication("matching", filepath.Join(td.Dir, "outcome.json"), errors.New("must not recollect winner"))
	store.SetFaultInjector(fault)
	state, err := tasks.observer().Resolve(td, observed, nil)
	if err != nil || fault.Calls() != 0 || state.Release == nil || state.Observation.Publication != task.PublicationCommitted {
		t.Fatalf("existing winner recollected or lost: %+v calls=%d err=%v", state, fault.Calls(), err)
	}
}

// A collector may link an outcome while the scheduler still has a pending
// snapshot. Its read-only diagnostic cannot survive a failed acting proof.
func TestSchedulerClosureWithholdsUnprovenCollectionRefusal(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	custodyfixture.RecordLifetime(t, td, nil, lifetimerecord.LifetimeTerminationCompleted)
	tasks := schedulerObservationFixture(store)
	observed, err := tasktaskstatus.Status(store, td, tasksuperroute.SupervisorOptions{}, "", tasks.dependencies.Catalog)
	if err != nil || observed.Inspection == nil || observed.Inspection.Publication != task.PublicationPending {
		t.Fatalf("initial observation = %+v, %v", observed, err)
	}
	winner, cleanup, err := td.Collect(predicateref.FixturePredicateRef())
	if errors.Join(cleanup, err) != nil {
		t.Fatal(errors.Join(cleanup, err))
	}
	path := filepath.Join(td.Dir, winner.Payload.Basename)
	if err = os.Rename(path, path+".hidden"); err != nil {
		t.Fatal(err)
	}
	store.SetFaultInjector(schedulefault.Directory(td.Dir))
	state, err := tasks.observer().Resolve(td, observed, nil)
	store.SetFaultInjector(nil)
	scheduleproof.RequireUnproven(t, state.Observation, state.Release, err)
	state, err = tasks.observer().Resolve(td, observed, nil)
	if !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, os.ErrNotExist) || state.Release != nil {
		t.Fatalf("proven missing payload = %+v, %v", state, err)
	}
	if err = os.Rename(path+".hidden", path); err != nil {
		t.Fatal(err)
	}
	state, err = tasks.observer().Resolve(td, observed, nil)
	if err != nil || state.Release == nil || state.Observation.Publication != task.PublicationCommitted {
		t.Fatalf("restored outcome = %+v, %v", state, err)
	}
}

// A published outcome becomes the occurrence's recorded result, so the
// scheduler releases on it only after proving the task directory durable.
func TestSchedulerClosureProvesAnExistingWinnerBeforeRecordingIt(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	custodyfixture.RecordLifetime(t, td, nil, lifetimerecord.LifetimeTerminationCompleted)
	if _, cleanupErr, err := td.Collect(predicateref.FixturePredicateRef()); errors.Join(cleanupErr, err) != nil {
		t.Fatal(errors.Join(cleanupErr, err))
	}
	tasks := schedulerObservationFixture(store)
	observed, err := tasktaskstatus.Status(store, td, tasksuperroute.SupervisorOptions{}, "", tasks.dependencies.Catalog)
	if err != nil {
		t.Fatal(err)
	}
	store.SetFaultInjector(schedulefault.Directory(td.Dir))
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	state, err := tasks.observer().Resolve(td, observed, nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || state.Release != nil || state.Observation.OutcomeSHA256 != "" || state.Observation.Publication != task.PublicationUnknown {
		t.Fatalf("release over an unproven winner = %+v, %v; want uncertain durability and nothing to record", state, err)
	}
	store.SetFaultInjector(nil)
	state, err = tasks.observer().Resolve(td, observed, nil)
	if err != nil || state.Release == nil || state.Observation.Publication != task.PublicationCommitted {
		t.Fatalf("release after the proof succeeds = %+v, %v; want the committed winner", state, err)
	}
}

// A pending closure still records the observation without release, so its
// published winner and digest are proven before the closure split.
func TestSchedulerPendingClosureProvesAnExistingWinnerBeforeRecordingIt(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, true)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	custodyfixture.RecordLifetime(t, td, nil, custodyfixture.LifetimeOpen)
	if _, cleanupErr, err := td.Collect(predicateref.FixturePredicateRef()); errors.Join(cleanupErr, err) != nil {
		t.Fatal(errors.Join(cleanupErr, err))
	}
	tasks := schedulerObservationFixture(store)
	observed, err := tasktaskstatus.Status(store, td, tasksuperroute.SupervisorOptions{}, "", tasks.dependencies.Catalog)
	if err != nil {
		t.Fatal(err)
	}
	store.SetFaultInjector(schedulefault.Directory(td.Dir))
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	state, err := tasks.observer().Resolve(td, observed, nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || state.Release != nil || state.Observation.OutcomeSHA256 != "" || state.Observation.Publication != task.PublicationUnknown {
		t.Fatalf("pending closure recorded an unproven winner = %+v, %v; want uncertain durability and nothing to record", state, err)
	}
	store.SetFaultInjector(nil)
	state, err = tasks.observer().Resolve(td, observed, nil)
	if err != nil || state.Release != nil || state.Observation.Publication != task.PublicationCommitted || state.Observation.OutcomeSHA256 == "" {
		t.Fatalf("pending closure after the proof succeeds = %+v, %v; want the committed winner without release", state, err)
	}
}

func TestSchedulerAdmissionPreservesConcreteFailureWithoutRawError(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	tasks := schedulerObservationFixture(store)
	definition := contract.Definition{DefinitionHeader: contract.DefinitionHeader{ScheduleID: strings.Repeat("e", 32), CreatedAt: time.Now().UTC(), Cron: "* * * * *", Timezone: "UTC", Request: schedulerequest.Request{Provider: "not-a-real-provider", CanonicalCwd: t.TempDir(), Config: taskrequest.TaskConfig{Permission: "read-only", Budget: "1m"}}}, Brief: []byte("bounded test")}
	state, err := tasks.Dispatch(schedulerruntime.DispatchRequest{TaskID: strings.Repeat("f", 32), Definition: definition})
	if err == nil || state.Attempt == nil || state.Attempt.Code == "admission_failed" || state.Attempt.Code == "" || state.Attempt.Stage == "" || state.Attempt.NextAction == "" {
		t.Fatalf("concrete admission cause lost: %+v %v", state, err)
	}
	if strings.Contains(state.Attempt.Message, "not-a-real-provider") {
		t.Fatal("raw request leaked into diagnostic")
	}
	if validation := scheduleoccurrence.ValidateAttempt(*state.Attempt); validation != nil {
		t.Fatalf("invalid persisted diagnostic: %v", validation)
	}
}

func TestScheduleExecutionFencedNeverStartedAdmission(t *testing.T) {
	state, td, schedules, _ := schedulefixture.Execution(t, false)
	observed, err := schedulerObservationFixture(state).Observe(td.TaskID)
	if err != nil || observed.Release == nil || observed.Release.Kind != scheduleoccurrence.ReleaseClosed {
		t.Fatalf("runtime did not fence the prepared never-started task: %+v, %v", observed, err)
	}
	if err := schedules.RecordObservation(t.Context(), scheduleoccurrence.OccurrenceObservation{TaskID: td.TaskID, Observation: observed.Observation}); err != nil {
		t.Fatal(err)
	}
	if err := schedules.Release(t.Context(), scheduleoccurrence.OccurrenceRelease{TaskID: td.TaskID, Release: *observed.Release}); err != nil {
		t.Fatal(err)
	}
	response, code, _ := schedulefixture.Run(t, Run, state.Root, "execution", td.TaskID)
	execution := schedulefixture.RequireRead(t, response, code)
	evidence := execution.LocalEvidence
	if evidence.Admission != task.AdmissionNotAdmitted.String() || response.Admission != task.AdmissionNotAdmitted.String() || evidence.Publication != task.PublicationUnknown.String() || response.Publication != task.PublicationUnknown.String() {
		t.Fatalf("fenced task admission or no-result publication misrepresented: %+v", response)
	}
	schedulefixture.AssertFenced(t, execution, observed.Release.Ref)
}

func TestScheduleExecutionSubmittedWithoutReceiptAdmission(t *testing.T) {
	state, td, _, _ := schedulefixture.Execution(t, false)
	_, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	permit, err := td.PrepareSubmission(meta.SupervisorConfig)
	if err != nil {
		t.Fatal(err)
	}
	if err := permit.Consume(); err != nil {
		t.Fatal(err)
	}
	if err := permit.Release(); err != nil {
		t.Fatal(err)
	}
	response, code, _ := schedulefixture.Run(t, Run, state.Root, "execution", td.TaskID)
	evidence := schedulefixture.RequireRead(t, response, code).LocalEvidence
	if evidence.Admission != task.AdmissionUnknown.String() || response.Admission != task.AdmissionUnknown.String() || evidence.SubmittedAt == "" || evidence.SupervisorReceipt || evidence.Publication != task.PublicationUnknown.String() || evidence.Payload != nil {
		t.Fatalf("submission without receipt became not-admitted or admitted: %+v", evidence)
	}
}
