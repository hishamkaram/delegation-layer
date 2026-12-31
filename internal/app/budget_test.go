package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/continuationview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/interruptproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/priorfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootjournal"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootrelease"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootrunner"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootstop"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskfiles"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/turnfixture"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	silencepolicy "github.com/hishamkaram/delegation-layer/internal/task/silence"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	taskofferread "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/offerread"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/resumption"
	taskpriortermination "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/priortermination"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

// These public-command tests replay a provider turn whose guardian closed the
// native lifetime because the budget elapsed: a budget empty-scope
// termination, a native worker Wait, a budget stop request without its derived
// terminated observation, a released runner lease, and no seal or outcome.
// The validated termination cause owns the timeout classification; the stop
// annotation and any earlier status poll are not required.

const budgetClosureStopID = "budget"

func budgetClosureSetup() rebootrunner.Setup {
	return rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedBudget, LaunchEnvironment: true}
}

// newBudgetClosureFixture records the request-only budget stop and proves the
// predecessor carries exactly the reported records before any command runs.
func newBudgetClosureFixture(t *testing.T, setup rebootrunner.Setup) *rebootFixture {
	t.Helper()
	fixture := newRebootFixture(t, setup)
	rebootstop.Request(t, fixture.td, budgetClosureStopID, "budget")
	requireBudgetClosureLifetime(t, fixture.td, lifetimerecord.LifetimeTerminationBudget)
	requireBudgetStopUnobserved(t, fixture)
	inspection, err := fixture.td.Inspect()
	if err != nil || inspection.SealExists || inspection.OutcomeExists || inspection.Publication != task.PublicationUnknown {
		t.Fatalf("inspection = %+v err=%v, want no seal or outcome", inspection, err)
	}
	return fixture
}

// requireBudgetClosureLifetime resolves the canonical native closure from the
// production stores and requires the named termination cause.
func requireBudgetClosureLifetime(t *testing.T, td *taskdir.TaskDir, cause string) {
	t.Helper()
	evidence, err := lifetimeread.LoadEvidence(t.Context(), td)
	if err != nil {
		t.Fatalf("canonical lifetime evidence did not load: %v", err)
	}
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	if err != nil || closure.Kind != lifetimeclosure.LifetimeClosureRegisteredNative {
		t.Fatalf("lifetime closure = %+v err=%v, want registered-native", closure, err)
	}
	if evidence.Termination == nil || evidence.Termination.Cause != cause || !evidence.Termination.ScopeEmpty {
		t.Fatalf("termination = %+v, want %s with empty scope", evidence.Termination, cause)
	}
	if wait := evidence.WorkerWait; wait == nil || wait.Result != lifetimerecord.LifetimeWorkerWaitExitError {
		t.Fatalf("worker completion = %+v, want native exit-error Wait", wait)
	}
}

// requireBudgetStopUnobserved proves no derived terminated annotation exists.
func requireBudgetStopUnobserved(t *testing.T, fixture *rebootFixture) {
	t.Helper()
	stops, err := fixture.td.ReadStopRecords()
	if err != nil || len(stops) != 1 || stops[0].Request == nil || stops[0].Request.Cause != "budget" || stops[0].Observation != nil {
		t.Fatalf("stop records = %+v err=%v, want one unobserved budget request", stops, err)
	}
	if resumption.HasTerminatedBudgetStop(stops) {
		t.Fatal("fixture already carries a terminated budget annotation")
	}
}

// requireBudgetTimedOut checks the timeout envelope: no outcome, payload, or
// failure, and resumable guidance from the observed provider identity.
func requireBudgetTimedOut(t *testing.T, fixture *rebootFixture, result commandResult, wantCode int) {
	t.Helper()
	response := result.response
	if result.code != wantCode || response.Status != "timed_out" || response.Publication != task.PublicationUnknown.String() || response.Outcome != nil || response.Payload != nil || response.Failure != nil {
		t.Fatalf("%s = code %d err=%v %+v, want exit %d timed_out", response.Command, result.code, result.err, response, wantCode)
	}
	if response.Command == "collect" && (response.Pending == nil || response.Pending.Kind != string(projected.PendingPublication)) {
		t.Fatalf("collect pending = %+v, want publication", response.Pending)
	}
	interruptproof.Continuation(t, fixture.req.TaskID, response, "observed", true)
}

func budgetClosureTerminationDigest(t *testing.T, td *taskdir.TaskDir) string {
	t.Helper()
	termination, err := td.ReadLifetimeTerminationContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	data, err := controlrecord.MarshalCanonical(termination)
	if err != nil {
		t.Fatal(err)
	}
	return taskdigest.ComputeSHA256(data)
}

func TestCollectFirstReportsBudgetClosureTimedOut(t *testing.T) {
	t.Parallel()
	fixture := newBudgetClosureFixture(t, budgetClosureSetup())
	before := taskfiles.Snapshot(t, fixture.td.Dir)
	testfile.Write(t, fixture.commandLog, nil)

	requireBudgetTimedOut(t, fixture, rebootCollect(t, fixture), 3)
	// Collect without a watch observes local records only: no supervisor
	// command, no derived annotation, and no handoff.
	if commands := string(testfile.Read(t, fixture.commandLog)); commands != "" {
		t.Fatalf("collect without watch ran supervisor commands %q", commands)
	}
	requireBudgetStopUnobserved(t, fixture)
	taskfiles.RequireUnchanged(t, before)
	rebootrelease.RequireBusy(t, fixture.successor, &fixture.req)
}

// The classification reads only lifetime records, so every provider catalog
// sees the same cause; the catalog decides resume guidance alone.
func TestBudgetClosureClassificationIsProviderIndependent(t *testing.T) {
	t.Parallel()
	fixture := newBudgetClosureFixture(t, budgetClosureSetup())
	for _, tc := range []struct {
		name      string
		catalog   commonprovider.Catalog
		mode      providercontract.ContinuationMode
		resumable bool
	}{
		{name: "native continuation provider", catalog: rebootDependencies(t, fixture).Catalog, mode: providercontract.ContinuationNative, resumable: true},
		{name: "unregistered provider", catalog: commonprovider.Catalog{}, mode: providercontract.ContinuationUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			offer, err := taskofferread.ObserveTimeoutContinuation(fixture.root, fixture.td, &fixture.req, &fixture.meta, tc.catalog)
			if err != nil || offer == nil || offer.Cause != resumption.ContinuationTimedOut || offer.Mode != string(tc.mode) || offer.Resumable != tc.resumable {
				t.Fatalf("offer = %+v err=%v, want timed_out mode=%s resumable=%t", offer, err, tc.mode, tc.resumable)
			}
		})
	}
	requireBudgetStopUnobserved(t, fixture)
}

func TestBudgetClosureClassificationIsOrderIndependent(t *testing.T) {
	t.Parallel()
	t.Run("status first", func(t *testing.T) {
		fixture := newBudgetClosureFixture(t, budgetClosureSetup())
		status := rebootStatus(t, fixture)
		requireBudgetTimedOut(t, fixture, status, 0)
		collected := rebootCollect(t, fixture)
		requireBudgetTimedOut(t, fixture, collected, 3)
		if *collected.response.Continuation != *status.response.Continuation {
			t.Fatalf("collect continuation = %+v, want status %+v", collected.response.Continuation, status.response.Continuation)
		}
	})
	t.Run("collect first then explicit continue", func(t *testing.T) {
		fixture := newBudgetClosureFixture(t, budgetClosureSetup())
		collected := rebootCollect(t, fixture)
		requireBudgetTimedOut(t, fixture, collected, 3)
		if err := taskpriortermination.PredecessorTerminated(fixture.root, fixture.td, &fixture.req, rebootSupervisorOptions(fixture)); err != nil {
			t.Fatalf("explicit continue after collect: %v", err)
		}
		// Without an observed stop the closure termination is the witness,
		// even though the displayed cause is a timeout.
		release, err := os.ReadFile(rebootrelease.Path(fixture.store.Root, &fixture.req))
		if err != nil {
			t.Fatal(err)
		}
		requireBudgetStopUnobserved(t, fixture)

		// A later derived annotation changes neither the classification nor
		// the stored handoff.
		rebootstop.BudgetObservation(t, fixture.td, budgetClosureStopID)
		requireBudgetTimedOut(t, fixture, rebootStatus(t, fixture), 0)
		requireBudgetTimedOut(t, fixture, rebootCollect(t, fixture), 3)
		if err = taskpriortermination.PredecessorTerminated(fixture.root, fixture.td, &fixture.req, rebootSupervisorOptions(fixture)); err != nil {
			t.Fatalf("explicit continue after later annotation: %v", err)
		}
		if after, readErr := os.ReadFile(rebootrelease.Path(fixture.store.Root, &fixture.req)); readErr != nil || !bytes.Equal(after, release) {
			t.Fatalf("later annotation rewrote the closure handoff: err=%v", readErr)
		}
		rebootrelease.RequireDigest(t, fixture.store.Root, &fixture.req, fixture.successor, budgetClosureTerminationDigest(t, fixture.td))
	})
}

func TestBudgetClosureKeepsCancellationAndCausePrecedence(t *testing.T) {
	t.Parallel()
	t.Run("budget closure with user stop", func(t *testing.T) {
		fixture := newBudgetClosureFixture(t, budgetClosureSetup())
		rebootstop.Request(t, fixture.td, strings.Repeat("c", 32), "user")
		for _, result := range []commandResult{rebootStatus(t, fixture), rebootCollect(t, fixture)} {
			response := result.response
			continuation, failure := response.Continuation, response.Failure
			wantCode := map[string]int{"status": 0, "collect": 3}[response.Command]
			if result.code != wantCode || response.Status != "timed_out" || continuation == nil || continuation.Resumable || continuation.ContinueCommand != "" || continuation.Reason != "task was cancelled by the user" {
				t.Fatalf("%s cancelled budget closure = code %d %+v", response.Command, result.code, response)
			}
			if failure == nil || failure.Code != "task_cancelled" || failure.NextAction != "stop_and_report" {
				t.Fatalf("%s failure = %+v, want task_cancelled/stop_and_report", response.Command, failure)
			}
		}
	})
	t.Run("user stop won requested cause", func(t *testing.T) {
		fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedRequested, LaunchEnvironment: true})
		requireBudgetClosureLifetime(t, fixture.td, lifetimerecord.LifetimeTerminationRequested)
		rebootstop.Request(t, fixture.td, strings.Repeat("c", 32), "user")
		requireInterruptedExitCodes(t, fixture, "observed", "stop_and_report")
	})
	t.Run("non-budget native closure", func(t *testing.T) {
		fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedRequested, LaunchEnvironment: true})
		requireBudgetClosureLifetime(t, fixture.td, lifetimerecord.LifetimeTerminationRequested)
		requireInterruptedExitCodes(t, fixture, "observed", "continue_task")
	})
	// A blocked provider that the runner ended, but could not report.
	t.Run("recovery closure", func(t *testing.T) {
		fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedRecovery, LaunchEnvironment: true})
		requireBudgetClosureLifetime(t, fixture.td, lifetimerecord.LifetimeTerminationRecovery)
		requireInterruptedExitCodes(t, fixture, "observed", "continue_task")
	})
}

func TestBudgetClosureWithoutWorkerWaitStaysPending(t *testing.T) {
	t.Parallel()
	fixture := newBudgetClosureFixture(t, budgetClosureSetup())
	if err := os.Remove(filepath.Join(fixture.td.Dir, "lifetime", "worker-wait.json")); err != nil {
		t.Fatal(err)
	}
	observed := rebootStatus(t, fixture)
	if observed.response.Status != "" || observed.response.Continuation != nil || observed.response.Failure != nil {
		t.Fatalf("status without worker Wait = code %d %+v, want no offer", observed.code, observed.response)
	}
	collected := rebootCollect(t, fixture)
	if collected.code != 3 || collected.response.Status != "" || collected.response.Continuation != nil || collected.response.Pending == nil || collected.response.Pending.Kind != "publication" || collected.response.Failure != nil {
		t.Fatalf("collect without worker Wait = code %d %+v, want pending publication", collected.code, collected.response)
	}
}

func TestMalformedBudgetClosureIsRefused(t *testing.T) {
	t.Parallel()
	fixture := newBudgetClosureFixture(t, budgetClosureSetup())
	testfile.Write(t, filepath.Join(fixture.td.Dir, filepath.Join("lifetime", "terminated.json")), []byte("{"))
	for _, result := range []commandResult{rebootStatus(t, fixture), rebootCollect(t, fixture)} {
		response := result.response
		if result.code != 1 || result.err == nil || response.Status == "timed_out" || response.Status == "interrupted" || (response.Continuation != nil && response.Continuation.Resumable) {
			t.Fatalf("%s with malformed termination = code %d err=%v %+v", response.Command, result.code, result.err, response)
		}
	}
}

func TestSealedBudgetClosureIsCollectedNotTimedOut(t *testing.T) {
	t.Parallel()
	setup := budgetClosureSetup()
	setup.Seal = true
	fixture := newRebootFixture(t, setup)
	requireBudgetClosureLifetime(t, fixture.td, lifetimerecord.LifetimeTerminationBudget)
	observed := rebootStatus(t, fixture)
	if observed.response.Status != "" || observed.response.Continuation != nil {
		t.Fatalf("status over sealed budget closure = code %d %+v, want no offer", observed.code, observed.response)
	}
	outcome := collectSealedRebootOutcome(t, fixture)
	requireTerminalRebootContinuation(t, fixture)
	rebootrelease.RequireDigest(t, fixture.store.Root, &fixture.req, fixture.successor, outcome.EvidenceSHA256)
}

// A rejected outcome is as authoritative as a committed one: the budget
// closure beside it never reports a timeout.
func TestRejectedOutcomeWinsOverBudgetClosure(t *testing.T) {
	t.Parallel()
	store, td, req := priorfixture.New(t, false, testPriorSession())
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	if err := td.ClaimSession(req.Provider, req.PriorSession.ConversationID); err != nil {
		t.Fatal(err)
	}
	turnfixture.SealRejected(t, td)
	rebootjournal.Record(t, td, rebootjournal.ClosedBudget)
	collected := collect(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: req.TaskID}}, storeDependencies{})
	if collected.response.Publication != task.PublicationRejected.String() || collected.response.Outcome == nil || collected.response.Status != "" || collected.response.Continuation != nil {
		t.Fatalf("collect with rejected outcome and budget closure = code %d err=%v %+v", collected.code, collected.err, collected.response)
	}
	observed := status(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: req.TaskID}}, Dependencies{ResourceChecker: resourcecheck.Clear()})
	if observed.code != 0 || observed.response.Publication != task.PublicationRejected.String() || observed.response.Status != "" || observed.response.Continuation != nil {
		t.Fatalf("status with rejected outcome and budget closure = code %d %+v", observed.code, observed.response)
	}
}

// turnfixture.SealRejected seals an empty answer with a failed exit under a consumed
// start permit, which the fixture predicate rejects at collection.

func TestSilenceClosureSurvivesMissingQueueAnnotation(t *testing.T) {
	for _, sealed := range []bool{false, true} {
		t.Run(map[bool]string{false: "unsealed", true: "sealed"}[sealed], func(t *testing.T) { checkSilenceClosureOffer(t, sealed) })
	}
}

func checkSilenceClosureOffer(t *testing.T, sealed bool) {
	t.Helper()
	fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedSilence, LaunchEnvironment: true, Seal: sealed})
	requireBudgetClosureLifetime(t, fixture.td, silencepolicy.StopCauseOutputSilence)
	records, err := fixture.td.ReadStopRecords()
	if err != nil || len(records) != 0 {
		t.Fatalf("unexpected derived stop annotations: %+v %v", records, err)
	}
	offer := readSilenceClosureOffer(t, fixture)
	if sealed && offer.Resumable {
		t.Fatal("uncollected seal authorized session handoff")
	}
	if !sealed && !offer.Resumable {
		t.Fatalf("closed unsealed turn lost continuation: %+v", offer)
	}
	response := controlresponse.New("status")
	continuationview.Offer(&response, fixture.root, offer)
	if response.Status != "idle_timed_out" || response.Failure == nil || response.Failure.Code != "task_idle_timed_out" {
		t.Fatalf("response=%+v", response)
	}
	if sealed {
		collectSealedRebootOutcome(t, fixture)
		offer = readSilenceClosureOffer(t, fixture)
		if !offer.Resumable {
			t.Fatalf("collected turn lost continuation: %+v", offer)
		}
	}
}

func readSilenceClosureOffer(t *testing.T, fixture *rebootFixture) *resumption.ContinuationOffer {
	t.Helper()
	offer, err := taskofferread.ObserveTimeoutContinuation(fixture.root, fixture.td, &fixture.req, &fixture.meta, rebootDependencies(t, fixture).Catalog)
	if err != nil || offer == nil || offer.Cause != resumption.ContinuationIdleTimedOut {
		t.Fatalf("offer=%+v err=%v", offer, err)
	}
	return offer
}

func TestIdleTimeoutRejectedCollectionPreservesContinuationGuidance(t *testing.T) {
	fixture := newRebootFixture(t, rebootrunner.Setup{Identity: true, Stage: rebootjournal.ClosedSilence, LaunchEnvironment: true, Seal: true, SealExitCode: 1})
	deps := rebootDependencies(t, fixture)
	deps.PredicateRegistry = predicate.Default
	args := Arguments{Values: commandinput.Values{Root: fixture.root, TaskID: fixture.req.TaskID}}
	collected := collect(args, deps.storeDependencies())
	if collected.code != 4 || collected.response.Publication != task.PublicationRejected.String() || collected.response.Outcome == nil {
		t.Fatalf("collect = code %d err=%v %+v", collected.code, collected.err, collected.response)
	}
	for _, result := range []commandResult{collected, status(args, deps)} {
		response := result.response
		if response.Status != "idle_timed_out" || response.Continuation == nil || !response.Continuation.Resumable || response.Continuation.ContinueCommand == "" || response.Failure == nil || response.Failure.Code != "task_idle_timed_out" || response.Failure.NextAction != "continue_task" {
			t.Fatalf("%s lost the proven idle-timeout continuation: %+v", response.Command, response)
		}
	}
}
