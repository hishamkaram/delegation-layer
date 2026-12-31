package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/interactionmode"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/ccrcapture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/ccrentry"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/ccrhome"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/ccrpredecessor"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/ccrprofile"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/continuationfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/interruptproof"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pipredecessor"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/priorfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootjournal"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootrelease"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootrunner"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootstop"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/successorhistory"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskfiles"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/config"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryalias"
	supervisorcontinuation "github.com/hishamkaram/delegation-layer/internal/supervisor/continuation"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	supervisorfixturestore "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/store"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	taskpriortermination "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/priortermination"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

// These public-command tests observe the reboot fixture's production stores:
// a closed native lifetime with no seal, outcome, or provider stop.

func rebootDependencies(t *testing.T, fixture *rebootFixture) Dependencies {
	t.Helper()
	deps := fixtureContinuationDependencies(t, nil, fixture.clientA)
	deps.SupervisorOptions, deps.RunnerExecutable = fixture.dependencies().SupervisorOptions, fixture.runner
	return deps
}

func rebootStatus(t *testing.T, fixture *rebootFixture) commandResult {
	t.Helper()
	return status(Arguments{Values: commandinput.Values{Root: fixture.root, TaskID: fixture.req.TaskID}}, rebootDependencies(t, fixture))
}

func rebootCollect(t *testing.T, fixture *rebootFixture) commandResult {
	t.Helper()
	return collect(Arguments{Values: commandinput.Values{Root: fixture.root, TaskID: fixture.req.TaskID}}, rebootDependencies(t, fixture).storeDependencies())
}

func requireInterruptedExitCodes(t *testing.T, fixture *rebootFixture, source, nextAction string) {
	t.Helper()
	observed := rebootStatus(t, fixture)
	if observed.code != 0 || observed.err != nil {
		t.Fatalf("status exit=%d err=%v, want 0", observed.code, observed.err)
	}
	interruptproof.Envelope(t, fixture.req.TaskID, observed.response, source, nextAction)
	collected := rebootCollect(t, fixture)
	if collected.code != 1 || collected.err == nil {
		t.Fatalf("collect exit=%d err=%v, want operational interruption 1", collected.code, collected.err)
	}
	interruptproof.Envelope(t, fixture.req.TaskID, collected.response, source, nextAction)
}

func TestStatusAndCollectReportRebootInterruption(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		identity bool
		source   string
	}{
		{name: "observed identity", identity: true, source: "observed"},
		{name: "recorded input", source: "recorded_input"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: tc.identity, Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true})
			requireInterruptedExitCodes(t, fixture, tc.source, "continue_task")
			// Observation never publishes or hands off the session.
			rebootproof.RequireUnpublished(t, fixture.td)
			rebootrelease.RequireBusy(t, fixture.successor, &fixture.req)
		})
	}
}

// A cooperative lifetime whose started worker's identity was never recorded
// closes on the worker's unbound Wait and an empty scope (#249). The turn
// published nothing, so both controls report the same honest interruption as
// any other closed, unpublished turn instead of staying pending.
func TestStatusAndCollectReportUnboundWorkerInterruption(t *testing.T) {
	t.Parallel()
	fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Stage: rebootjournal.ClosedUnboundWorker, LaunchEnvironment: true, Unstarted: true})
	evidence, err := lifetimeread.LoadEvidence(t.Context(), fixture.td)
	if err != nil {
		t.Fatal(err)
	}
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	if err != nil || closure.Kind != lifetimeclosure.LifetimeClosureRegisteredNative || evidence.Worker != nil || len(evidence.Launches) != 0 {
		t.Fatalf("fixture closure = %+v err=%v worker=%+v launches=%d, want unbound registered-native", closure, err, evidence.Worker, len(evidence.Launches))
	}
	requireInterruptedExitCodes(t, fixture, "recorded_input", "continue_task")
	rebootproof.RequireUnpublished(t, fixture.td)
}

func TestStatusAndCollectKeepPendingWithoutClosedReleasedLifetime(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		setup rebootrunner.Setup
	}{
		{name: "open lifetime", setup: rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.Open}},
		{name: "held runner lease", setup: rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, HoldRunnerLease: true}},
		{name: "held runner lease after budget closure", setup: rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedBudget, HoldRunnerLease: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.setup.LaunchEnvironment = true
			fixture := newRebootFixture(t, tc.setup)
			// An open lifetime with an unprovable boot keeps its existing
			// recovery error; neither control may report an interruption.
			observed := rebootStatus(t, fixture)
			if observed.response.Status != "" || observed.response.Continuation != nil || observed.response.Failure != nil {
				t.Fatalf("status = code %d %+v, want no interruption", observed.code, observed.response)
			}
			collected := rebootCollect(t, fixture)
			if collected.code != 3 || collected.response.Pending == nil || collected.response.Pending.Kind != "publication" || collected.response.Failure != nil {
				t.Fatalf("collect = code %d %+v, want pending publication", collected.code, collected.response)
			}
		})
	}
}

func TestUserCancellationSuppressesAutomaticRebootContinuation(t *testing.T) {
	t.Parallel()
	t.Run("interrupted", func(t *testing.T) {
		fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true})
		rebootstop.Record(t, fixture.td, strings.Repeat("c", 32), "user")
		requireInterruptedExitCodes(t, fixture, "observed", "stop_and_report")
		if reason := rebootStatus(t, fixture).response.Continuation.Reason; reason != "task was cancelled by the user" {
			t.Fatalf("cancellation reason = %q", reason)
		}
		// Suppressed guidance never blocks an explicit continue.
		if err := taskpriortermination.PredecessorTerminated(fixture.root, fixture.td, &fixture.req, rebootSupervisorOptions(fixture)); err != nil {
			t.Fatalf("explicit continue after cancellation was refused: %v", err)
		}
		if err := fixture.successor.ClaimSession(fixture.req.Provider, fixture.req.PriorSession.ConversationID); err != nil {
			t.Fatal(err)
		}
	})
}

func TestUnreadableCancellationIsReportedNotHidden(t *testing.T) {
	t.Parallel()
	fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true})
	id := strings.Repeat("c", 32)
	rebootstop.Record(t, fixture.td, id, "user")
	if err := os.WriteFile(filepath.Join(fixture.td.Dir, "stop", id+".request.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, result := range []commandResult{rebootStatus(t, fixture), rebootCollect(t, fixture)} {
		if result.code != 1 || result.err == nil || result.response.Failure != nil || (result.response.Continuation != nil && result.response.Continuation.Resumable) {
			t.Fatalf("%s with unreadable cancellation = code %d err=%v %+v", result.response.Command, result.code, result.err, result.response)
		}
	}
}

func TestCommittedOutcomeWinsOverClosedLifetime(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		stage rebootjournal.Stage
	}{
		{name: "previous boot", stage: rebootjournal.ClosedPreviousBoot},
		{name: "budget", stage: rebootjournal.ClosedBudget},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, td, req := priorfixture.New(t, true, testPriorSession())
			defer lifecyclefixture.CloseAppTestTask(t, store, td)
			if err := td.ClaimSession(req.Provider, req.PriorSession.ConversationID); err != nil {
				t.Fatal(err)
			}
			rebootjournal.Record(t, td, tc.stage)
			collected := collect(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: req.TaskID}}, storeDependencies{})
			if collected.code != 0 || collected.response.Publication != task.PublicationCommitted.String() || collected.response.Outcome == nil || collected.response.Status != "" || collected.response.Failure != nil {
				t.Fatalf("collect with outcome and closed lifetime = code %d %+v", collected.code, collected.response)
			}
			observed := status(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: req.TaskID}}, Dependencies{ResourceChecker: resourcecheck.Clear()})
			if observed.code != 0 || observed.response.Publication != task.PublicationCommitted.String() || observed.response.Status != "" || observed.response.Failure != nil {
				t.Fatalf("status with outcome and closed lifetime = code %d %+v", observed.code, observed.response)
			}
		})
	}
}

// A fresh predecessor without provider identity fails at the session stage
// with the continuation family code, and creates no successor.
func TestContinueReportsMissingSessionAsContinuationUnavailable(t *testing.T) {
	t.Parallel()
	fixture := newRebootFixture(t, rebootrunner.Setup{Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true})
	result := continueTask(Arguments{Values: commandinput.Values{Root: fixture.root, TaskID: fixture.req.TaskID, Config: taskrequest.TaskConfig{Budget: "1m"}}}, rebootDependencies(t, fixture))
	if result.code != 2 || !errors.Is(result.err, os.ErrNotExist) {
		t.Fatalf("continue without session = code %d err=%v", result.code, result.err)
	}
	var output bytes.Buffer
	if err := responsejson.WriteResponse(&output, "continue", &result.response, result.err); err != nil {
		t.Fatal(err)
	}
	var decoded controlresponse.Envelope
	if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.TaskRecord != "not_created" || decoded.TaskID != "" || decoded.Failure == nil || decoded.Failure.Stage != "load-continuation-session" || decoded.Failure.Code != "continuation_unavailable" || decoded.Failure.NextAction != "stop_and_report" {
		t.Fatalf("continue session failure envelope = %+v", decoded)
	}
}

func TestContinuationFailureReasonPreservesRefusalAndPrivacy(t *testing.T) {
	const privateDetail = "PRIVATE-session-env-token-/private/provider/account"
	opaque := &fs.PathError{Op: "private-operation", Path: privateDetail, Err: fs.ErrPermission}
	for _, tc := range []struct {
		name        string
		environment bool
		heldLease   bool
		cause       error
		exitCode    int
		code        string
		reason      string
	}{
		{name: "unrecorded environment", exitCode: 1, code: "continuation_unavailable", reason: "predecessor_environment_unrecorded"},
		{name: "held runner lease", environment: true, heldLease: true, exitCode: 1, code: "continuation_unavailable", reason: "predecessor_runner_lease_busy"},
		{name: "opaque admission fault", environment: true, cause: opaque, exitCode: 1, code: "continuation_unavailable", reason: "continuation_validation_failed"},
		{name: "identity cause keeps priority", environment: true, cause: errors.Join(opaque, taskfault.ErrIdentityMismatch), exitCode: 2, code: "task_identity_mismatch"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: tc.environment, HoldRunnerLease: tc.heldLease})
			before := taskfiles.Snapshot(t, fixture.td.Dir)
			ids, err := fixture.store.TaskIDs(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			deps := rebootDependencies(t, fixture)
			if tc.cause != nil {
				deps.Catalog = fixtureContinuationDependencies(t, func(taskspec.TaskRecord, metarecord.MetaRecord, taskspec.TaskRecord) error { return tc.cause }, fixture.clientA).Catalog
			}
			result := dispatch(Arguments{Values: commandinput.Values{Root: fixture.root, TaskID: strings.Repeat("7", 32), ResumeTask: fixture.req.TaskID, Provider: fixture.req.Provider, Cwd: fixture.req.CanonicalCwd, Config: fixture.req.RequestedConfig, BriefBytes: []byte("continue")}}, deps)
			if result.code != tc.exitCode || result.err == nil {
				t.Fatalf("refusal = code %d error %v, want refusal code %d", result.code, result.err, tc.exitCode)
			}
			continuationfailure.Original(t, result.err, tc.cause, tc.heldLease, privateDetail)
			continuationfailure.Public(t, result.response, result.err, tc.code, tc.reason, privateDetail)
			after, listErr := fixture.store.TaskIDs(t.Context())
			if listErr != nil || !reflect.DeepEqual(ids, after) {
				t.Fatalf("refused continuation created successor: before=%v after=%v error=%v", ids, after, listErr)
			}
			taskfiles.RequireUnchanged(t, before)
			rebootrelease.RequireNone(t, fixture.store.Root, &fixture.req, fixture.successor)
		})
	}
}

func TestContinuationWithoutInspectionHeadFollowsPrivateSuccessor(t *testing.T) {
	for _, testCase := range []struct {
		name      string
		history   [][2]string
		published string
	}{
		{name: "A to B", history: [][2]string{{"A", "B"}}, published: "B"},
		{name: "A to B to C", history: [][2]string{{"A", "B"}, {"B", "C"}}, published: "C"},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newContinuationSuccessorTestState(t)
			successorhistory.Seed(t, fixture, testCase.history, testCase.published)
			for _, gate := range []string{"rebind", "exclusive revalidation"} {
				t.Run(gate, func(t *testing.T) {
					assertContinuationSuccessorTestGate(t, fixture, gate, fixture.Binding("A"), fixture.Binding(testCase.published), nil)
				})
			}
		})
	}
}

func TestContinuationWithoutInspectionHeadRevalidatesNewerSuccessor(t *testing.T) {
	fixture := newContinuationSuccessorTestState(t)
	successorhistory.Seed(t, fixture, [][2]string{{"A", "B"}}, "B")
	assertContinuationSuccessorTestGate(t, fixture, "rebind", fixture.Binding("A"), fixture.Binding("B"), nil)

	// A second migration wins between admission's shared observation and its
	// exclusive preparation. The second gate must resolve from B again.
	successorhistory.Seed(t, fixture, [][2]string{{"A", "B"}, {"B", "C"}}, "C")
	assertContinuationSuccessorTestGate(t, fixture, "exclusive revalidation", fixture.Binding("B"), fixture.Binding("C"), nil)
}

func TestContinuationWithoutInspectionHeadRetainsIncompletePublication(t *testing.T) {
	for _, blocker := range []string{"migration journal", "identity publication", "recovery alias"} {
		t.Run(blocker, func(t *testing.T) {
			fixture := newContinuationSuccessorTestState(t)
			successorhistory.Seed(t, fixture, [][2]string{{"A", "B"}}, "B")
			successorhistory.Block(t, fixture, blocker)
			if complete, err := generationhistory.Complete(fixture.Store.Root, fixture.Binding("B")); err != nil || complete {
				t.Fatalf("fixture is not a valid incomplete publication: complete=%t err=%v", complete, err)
			}
			for _, gate := range []string{"rebind", "exclusive revalidation"} {
				t.Run(gate, func(t *testing.T) {
					assertContinuationSuccessorTestGate(t, fixture, gate, fixture.Binding("A"), supervisorref.SupervisorRef{}, queueprotocol.ErrPrivateSupervisorMigrationRequired)
				})
			}
		})
	}
}

func TestContinueRejectsIncompatibleSuccessorBeforePrivateSupervisorRecovery(t *testing.T) {
	fixture := newContinuationSuccessorTestState(t)
	successorhistory.Seed(t, fixture, [][2]string{{"A", "B"}}, "B")
	successorhistory.Block(t, fixture, "recovery alias")
	predecessor := ccrpredecessor.Compatibility(t, fixture, fixture.Binding("A"))
	before := supervisorfixturestore.SnapshotStore(t, fixture.Store.Root)

	result := continueTask(Arguments{Values: commandinput.Values{Root: fixture.Store.Root, TaskID: predecessor.TaskID, Config: taskrequest.TaskConfig{Budget: "1m", Model: "litellm-glm-5-2-successor"}}}, Dependencies{ResourceChecker: resourcecheck.Clear(), InitialSupervisorExecutable: filepath.Join(t.TempDir(), "missing-pueue")})
	if result.code != 2 || !errors.Is(result.err, providerpermission.ErrUnsupportedOption) {
		t.Fatalf("incompatible continuation result=%+v, want unsupported model override before supervisor recovery", result)
	}
	if result.response.TaskRecord != "not_created" || result.response.TaskID != "" {
		t.Fatalf("incompatible continuation created or exposed a successor: %+v", result.response)
	}
	if !maps.Equal(before, supervisorfixturestore.SnapshotStore(t, fixture.Store.Root)) {
		t.Fatal("incompatible continuation changed private supervisor state")
	}
	present, err := recoveryalias.Present(fixture.Store.Root)
	if err != nil || !present {
		t.Fatalf("incompatible continuation changed the recovery alias: present=%t err=%v", present, err)
	}
}

func TestRefusedContinuationNamesTheModeItAskedFor(t *testing.T) {
	fixture := newContinuationSuccessorTestState(t)
	successorhistory.Seed(t, fixture, [][2]string{{"A", "B"}}, "B")
	successorhistory.Block(t, fixture, "recovery alias")
	predecessor := ccrpredecessor.Compatibility(t, fixture, fixture.Binding("A"))

	result := continueTask(Arguments{Values: commandinput.Values{Root: fixture.Store.Root, TaskID: predecessor.TaskID, Config: taskrequest.TaskConfig{Budget: "1m", Model: "litellm-glm-5-2-successor", Interactive: true}}}, Dependencies{ResourceChecker: resourcecheck.Clear(), InitialSupervisorExecutable: filepath.Join(t.TempDir(), "missing-pueue")})
	if result.code != 2 || !errors.Is(result.err, providerpermission.ErrUnsupportedOption) || result.response.TaskRecord != "not_created" {
		t.Fatalf("interactive continuation with an unsupported model override: %+v", result)
	}
	if result.response.InteractionMode != interactionmode.Interactive {
		t.Fatalf("refusal names mode %q", result.response.InteractionMode)
	}
}

func TestContinuationSuccessorPreservesCCRHistoricalModelSelection(t *testing.T) {
	previous := ccrprofile.Previous(t)
	for _, testCase := range ccrprofile.Cases(previous) {
		t.Run(testCase.Name, func(t *testing.T) {
			fixture, owner := newCCRContinuationSuccessorTestState(t)
			successorhistory.Seed(t, fixture, [][2]string{{"A", "B"}}, "B")
			successorhistory.Block(t, fixture, "recovery alias")
			workspace, ccrHome := ccrhome.Install(t)
			runCCRContinuationSuccessorCase(t, fixture, owner, workspace, ccrHome, testCase)
		})
	}
}

func TestRunContinuationPreservesCCRHistoricalModelSelection(t *testing.T) {
	previous := ccrprofile.Previous(t)
	testCase := ccrprofile.Cases(previous)[1]
	for _, entryPoint := range []string{"continue --task", "dispatch --resume"} {
		t.Run(entryPoint, func(t *testing.T) {
			runCCRContinuationEntryPoint(t, entryPoint, testCase)
		})
	}
}

func runCCRContinuationEntryPoint(t *testing.T, entryPoint string, testCase ccrprofile.Case) {
	t.Helper()
	fixture, owner := newCCRContinuationSuccessorTestState(t)
	successorhistory.Seed(t, fixture, [][2]string{{"A", "B"}}, "B")
	successorhistory.Block(t, fixture, "recovery alias")
	workspace, ccrHome := ccrhome.Install(t)
	predecessor := ccrpredecessor.WithPredicate(t, fixture, workspace, ccrHome, testCase.Predicate)

	initialExecutable := filepath.Join(t.TempDir(), "missing-pueue")

	var candidate providercandidate.ProfileCandidate
	catalog := ccrcapture.Catalog(t, &candidate)
	briefPath := filepath.Join(workspace, "follow-up.md")
	if err := os.WriteFile(briefPath, []byte("continue this CCR session"), 0o600); err != nil {
		t.Fatal(err)
	}
	args, wantCode, wantStage := ccrentry.Invocation(t, entryPoint, fixture, workspace, briefPath, predecessor, testCase)

	deps := withSupervisorProbeRouting(t, Dependencies{
		ResourceChecker: resourcecheck.Clear(),
		Catalog:         catalog, InitialSupervisorExecutable: initialExecutable,
		SupervisorOptions: pueue.Options{ControlOwnerExecutable: applaunch.Executable(t)},
	}, owner)
	var stdout, stderr bytes.Buffer
	code := Run(args, &stdout, &stderr, deps)
	ccrentry.RequireResponse(t, entryPoint, code, &stdout, &stderr, wantCode, wantStage)
	ccrprofile.Require(t, entryPoint, candidate, testCase)
}

func runCCRContinuationSuccessorCase(t *testing.T, fixture successorhistory.State, owner *componentfixture.Owner, workspace, ccrHome string, testCase ccrprofile.Case) {
	t.Helper()
	predecessor := ccrpredecessor.WithPredicate(t, fixture, workspace, ccrHome, testCase.Predicate)

	transport := installedGenerationCandidate(t, fixture.Store, fixture.Binding("B"))

	var candidate providercandidate.ProfileCandidate
	catalog := ccrcapture.Catalog(t, &candidate)
	before := supervisorfixturestore.SnapshotStore(t, fixture.Store.Root)
	deps := withSupervisorProbeRouting(t, Dependencies{
		ResourceChecker: resourcecheck.Clear(),
		Catalog:         catalog, InitialSupervisorExecutable: transport.ClientExecutable,
		SupervisorOptions: pueue.Options{ControlOwnerExecutable: applaunch.Executable(t)},
	}, owner)
	result := continueTask(Arguments{Values: commandinput.Values{Root: fixture.Store.Root, TaskID: predecessor.TaskID, Config: taskrequest.TaskConfig{Budget: "1m", Model: testCase.Model}}}, deps)
	if result.code != 1 || !errors.Is(result.err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("continuation result=%+v, want blocked supervisor recovery after admission", result)
	}
	if result.response.TaskRecord != "not_created" || recordid.ValidateTaskID(result.response.TaskID) != nil || result.response.TaskID == predecessor.TaskID {
		t.Fatalf("continuation lost its uncreated successor identity: %+v", result.response)
	}
	failure := dispatchfailure.Classify(result.err, result.response.TaskRecord)
	wantFailure := failureview.Failure{Code: "supervisor_upgrade_required", ReasonCode: "historical_target_not_ready", Stage: "resolve-predecessor", NextAction: "stop_and_report"}
	if failure != wantFailure {
		t.Fatalf("continuation lost supervisor recovery guidance: %+v", failure)
	}
	if !maps.Equal(before, supervisorfixturestore.SnapshotStore(t, fixture.Store.Root)) {
		t.Fatal("continuation changed state-root files before supervisor recovery")
	}
	ccrprofile.Require(t, "continueTask", candidate, testCase)
}

func TestInvalidPiContinuationOptionDoesNotRecoverPrivateSupervisor(t *testing.T) {
	// Unknown well-formed levels pass through; an option-like literal is invalid.
	for _, testCase := range []struct {
		name string
		run  func(successorhistory.State, *taskspec.TaskRecord, Dependencies) commandResult
	}{
		{
			name: "continue",
			run: func(fixture successorhistory.State, predecessor *taskspec.TaskRecord, deps Dependencies) commandResult {
				return continueTask(Arguments{Values: commandinput.Values{Root: fixture.Store.Root, TaskID: predecessor.TaskID, Config: taskrequest.TaskConfig{Budget: "1m", Effort: "--tools"}}}, deps)
			},
		},
		{
			name: "dispatch resume",
			run: func(fixture successorhistory.State, predecessor *taskspec.TaskRecord, deps Dependencies) commandResult {
				return dispatch(Arguments{Values: commandinput.Values{Root: fixture.Store.Root, Provider: picontract.Provider, Cwd: predecessor.CanonicalCwd, BriefBytes: []byte("continue the exact Pi session"), ResumeTask: predecessor.TaskID, Config: taskrequest.TaskConfig{Permission: config.ModeReadOnly, Budget: "1m", Effort: "--tools"}}}, deps)
			},
		},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			fixture := newContinuationSuccessorTestState(t)
			successorhistory.Seed(t, fixture, [][2]string{{"A", "B"}}, "B")
			successorhistory.Block(t, fixture, "recovery alias")
			predecessor := pipredecessor.Create(t, fixture, fixture.Binding("A"))
			before := supervisorfixturestore.SnapshotStore(t, fixture.Store.Root)
			result := testCase.run(fixture, predecessor, Dependencies{ResourceChecker: resourcecheck.Clear(), InitialSupervisorExecutable: filepath.Join(t.TempDir(), "missing-pueue")})

			if result.code != 2 || !errors.Is(result.err, picontract.ErrUnsupportedProfile) {
				t.Fatalf("invalid Pi continuation result=%+v, want malformed effort rejection before supervisor recovery", result)
			}
			if result.response.TaskRecord != "not_created" {
				t.Fatalf("invalid Pi continuation created a successor: %+v", result.response)
			}
			if testCase.name == "continue" && result.response.TaskID != "" {
				t.Fatalf("continue exposed an uncreated successor: %+v", result.response)
			}
			if !maps.Equal(before, supervisorfixturestore.SnapshotStore(t, fixture.Store.Root)) {
				t.Fatal("invalid Pi continuation changed private supervisor state")
			}
			present, err := recoveryalias.Present(fixture.Store.Root)
			if err != nil || !present {
				t.Fatalf("invalid Pi continuation changed the recovery alias: present=%t err=%v", present, err)
			}
		})
	}
}

func assertContinuationSuccessorTestGate(t *testing.T, fixture successorhistory.State, gate string, saved, want supervisorref.SupervisorRef, wantErr error) {
	t.Helper()
	assertSupervisorProbeTestNoAdmissionAuthority(t, fixture.Store)
	before := supervisorfixturestore.SnapshotStore(t, fixture.Store.Root)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	var got supervisorref.SupervisorRef
	var err error
	switch gate {
	case "rebind":
		got, err = supervisorcontinuation.RebindContinuation(ctx, fixture.Store.Root, saved, continuationSupervisorOptions(Dependencies{ResourceChecker: resourcecheck.Clear()}))
	case "exclusive revalidation":
		// Exercise the actual exclusive owner, including its recovery-alias
		// handling, rather than invoking the revalidation helper in isolation.
		got, err = supervisorcontinuation.PrepareContinuationSuccessor(ctx, fixture.Store.Root, saved, continuationSupervisorOptions(Dependencies{ResourceChecker: resourcecheck.Clear()}))
	default:
		t.Fatalf("unknown continuation gate %q", gate)
	}
	if !errors.Is(err, wantErr) {
		t.Errorf("%s returned error %v, want %v", gate, err, wantErr)
	}
	if wantErr == nil && got != want {
		t.Errorf("%s did not follow the published chain: got=%+v want=%+v", gate, got, want)
	}
	if wantErr != nil && got != (supervisorref.SupervisorRef{}) && got != saved {
		t.Errorf("%s exposed a successor before publication completed: %+v", gate, got)
	}
	if !maps.Equal(before, supervisorfixturestore.SnapshotStore(t, fixture.Store.Root)) {
		t.Fatal("continuation gate changed state-root files")
	}
	assertSupervisorProbeTestNoAdmissionAuthority(t, fixture.Store)
}

func newContinuationSuccessorTestState(t *testing.T) successorhistory.State {
	t.Helper()
	store := openContinuationSuccessorTestStoreAt(t, filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "state"))
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	return successorhistory.New(t, store)
}

func newCCRContinuationSuccessorTestState(t *testing.T) (successorhistory.State, *componentfixture.Owner) {
	t.Helper()
	userHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	owner := componentfixture.NewIn(t, componentfixture.Finite, userHome)
	store := openContinuationSuccessorTestStoreAt(t, owner.Root())
	owner.OwnStore(t, store)
	return successorhistory.New(t, store), owner
}

func openContinuationSuccessorTestStoreAt(t *testing.T, root string) *taskdir.Store {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(root, ".probe"), 0o700); err != nil {
		t.Fatal(err)
	}
	// These tests start with a published root. Seed its immutable record and
	// lock directly; store initialization and staging are outside this scope.
	successorhistory.WriteRecord(t, filepath.Join(root, "root.json"), rootrecord.RootRecord{
		SchemaVersion: task.SchemaVersion, RootID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		CreatedAt: "2026-10-09T00:00:00Z",
	})
	testfile.Write(t, filepath.Join(root, ".maintenance.lock"), nil)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	store, err := openStoreContext(ctx, root, Dependencies{ResourceChecker: resourcecheck.Clear()}.storeDependencies(), false)
	if err != nil {
		t.Fatal(err)
	}
	return store
}
