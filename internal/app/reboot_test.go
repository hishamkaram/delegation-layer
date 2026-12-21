package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalpair"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicaltask"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/interruptproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativeintent"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/queuedrepair"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootidentity"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootjournal"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootrelease"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootrunner"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rebootstop"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/repairscan"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/runnerqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/statusfact"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskfiles"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	taskofferread "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/offerread"
	taskresumption "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/resumption"
	tasksessionref "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"
	taskpriorresolution "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/priorresolution"
	taskpriortermination "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/priortermination"
	taskprojected "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	tasksuperroute "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
)

// rebootFixture is the historical private-supervisor fixture whose only queue
// row is Ended, plus an optional unclaimed successor over the same session.
type rebootFixture struct {
	*historicalSupervisorFixture
	successor *taskdir.TaskDir
}

func newRebootFixture(t *testing.T, setup rebootrunner.Setup) *rebootFixture {
	t.Helper()
	base := newHistoricalSupervisorFixturePaths(t)
	workspace, _ := prepareHistoricalSupervisorExecutables(t, base)
	base.options = historicalpair.Options()
	prepareRebootPredecessorTask(t, base, workspace, setup)
	runnerqueue.Killed(t, base.statusPath, base.req.RootID, base.req.TaskID, base.receipt.NumericTaskID)
	jobs, err := queuestatus.ParseStatus(testfile.Read(t, base.statusPath), base.predecessor.ObservedVersion)
	if err != nil || len(jobs) != 1 || jobs[0].ID != 7 || jobs[0].State != queueprotocol.StateEnded {
		t.Fatalf("fixture did not publish an actual Ended row: jobs=%+v err=%v", jobs, err)
	}
	prepareCompleteStashedObservationClient(t, base)
	setup.Record(t, base.td, &base.req)
	fixture := &rebootFixture{historicalSupervisorFixture: base}
	if setup.Prior != nil {
		prior := &taskspec.PriorSession{Provider: base.req.Provider, ConversationID: setup.Prior.ConversationID, PredecessorTaskID: base.req.TaskID}
		fixture.successor, _ = lifecyclefixture.NewAppTaskInStore(t, base.store, strings.Repeat("d", 32), false, prior)
		t.Cleanup(func() {
			if err := fixture.successor.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	return fixture
}

func prepareRebootPredecessorTask(t *testing.T, fixture *historicalSupervisorFixture, workspace string, setup rebootrunner.Setup) {
	t.Helper()
	bindHistoricalSupervisorFixture(t, fixture)
	store := fixture.store
	brief := []byte("reboot continuation predecessor")
	request := historicaltask.Record(store.RootID, workspace, brief)
	request.PriorSession = setup.Prior
	profile := fixtureturn.ExecutionProfile(&request, fixture.provider, nil)
	meta := taskmeta.NewMeta(request, profile, fixture.predecessor, fixture.runner, metarecord.RunnerOwnershipCustom, "reboot-continuation-test")
	if setup.LaunchEnvironment {
		meta.Environment, meta.EnvironmentRecorded = []string{"LANG=C"}, true
	}
	td, err := store.CreateTask(request.TaskID, &request, brief, &meta)
	fixture.td = td
	fixture.component.OwnTask(td)
	if err != nil {
		t.Fatal(err)
	}
	persistedRequest, persistedMeta, err := fixture.td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	fixture.req, fixture.meta = *persistedRequest, *persistedMeta
	recordHistoricalSupervisorAdmission(t, fixture)
}

// rebootContinuationAdmission builds the successor request and predecessor
// options for a direct taskpriorresolution.ResolvePredecessor call.
func rebootContinuationAdmission(t *testing.T, fixture *rebootFixture) (taskspec.TaskRecord, taskpriorresolution.PredecessorOptions) {
	t.Helper()
	request, err := admissionrequest.BuildRequest(fixture.store.RootID, strings.Repeat("7", 32), fixture.req.Provider, fixture.req.CanonicalCwd, fixture.req.RequestedConfig, []byte("continue"), nil)
	if err != nil {
		t.Fatal(err)
	}
	deps := rebootDependencies(t, fixture).normalized()
	return request, taskpriorresolution.PredecessorOptions{Admission: staticAdmissionOptions(deps.withCapturedEnvironment()), Supervisor: supervisorAdmissionOptions(deps, deps.SupervisorOptions)}
}

func rebootSupervisorOptions(fixture *rebootFixture) tasksuperroute.SupervisorOptions {
	return tasksuperroute.SupervisorOptions{Options: fixture.options, Lookup: installation.ExecutableLookup{InitialExecutable: fixture.clientA}, OpenStore: openNativeSupervisorStore}
}

// These are desired-behavior regressions for a machine reboot that left a
// provider turn without provider.exit or outcome.json. The queue row is Ended
// and the native lifetime journal is closed by previous-boot evidence, so the
// provider session can safely be handed to a successor.

func TestPredecessorTerminatedReleasesRebootClosedContinuation(t *testing.T) {
	t.Parallel()
	fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot})
	rebootproof.RequireClosedPreconditions(t, fixture.td, &fixture.req)
	rebootrelease.RequireBusy(t, fixture.successor, &fixture.req)
	before := taskfiles.Snapshot(t, fixture.td.Dir)

	if err := taskpriortermination.PredecessorTerminated(fixture.root, fixture.td, &fixture.req, rebootSupervisorOptions(fixture)); err != nil {
		t.Fatalf("reboot-closed predecessor was not released for continuation: %v", err)
	}
	if err := fixture.successor.ClaimSession(fixture.req.Provider, fixture.req.PriorSession.ConversationID); err != nil {
		t.Fatalf("successor could not claim the reboot-released session: %v", err)
	}
	rebootproof.RequireUnpublished(t, fixture.td)
	taskfiles.RequireUnchanged(t, before)
}

func TestPredecessorTerminatedAcceptsRebootClosedFirstTurn(t *testing.T) {
	fixture := newRebootFixture(t, rebootrunner.Setup{Identity: true, Stage: rebootjournal.ClosedPreviousBoot})
	rebootproof.RequireClosedPreconditions(t, fixture.td, &fixture.req)
	before := taskfiles.Snapshot(t, fixture.td.Dir)

	if err := taskpriortermination.PredecessorTerminated(fixture.root, fixture.td, &fixture.req, rebootSupervisorOptions(fixture)); err != nil {
		t.Fatalf("reboot-closed first-turn predecessor was refused: %v", err)
	}
	rebootproof.RequireUnpublished(t, fixture.td)
	taskfiles.RequireUnchanged(t, before)
}

func TestResolvePredecessorAcceptsRebootClosedContinuation(t *testing.T) {
	t.Parallel()
	fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot})
	rebootproof.RequireClosedPreconditions(t, fixture.td, &fixture.req)
	request, options := rebootContinuationAdmission(t, fixture)

	resolved, err := taskpriorresolution.ResolvePredecessor(fixture.store, options, request, fixture.req.TaskID)
	if err != nil {
		t.Fatalf("resolve-predecessor refused a reboot-closed predecessor: %v", err)
	}
	if resolved.Provider != fixture.req.Provider || resolved.ConversationID != fixture.req.PriorSession.ConversationID || resolved.PredecessorTaskID != fixture.req.TaskID {
		t.Fatalf("resolved continuation = %+v", resolved)
	}
	if err = fixture.successor.ClaimSession(fixture.req.Provider, resolved.ConversationID); err != nil {
		t.Fatalf("successor could not claim the reboot-released session: %v", err)
	}
}

// The controls below share the Ended queue row and must stay refused: the queue
// alone, an open lifetime journal, or a live runner lease is not a handoff.
func TestPredecessorTerminatedRefusesRebootWithoutClosedLifetime(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		setup rebootrunner.Setup
	}{
		{name: "queue row Ended without lifetime records", setup: rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.None}},
		{name: "open registered lifetime with unprovable boot identity", setup: rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.Open}},
		{name: "closed lifetime with held runner lease", setup: rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, HoldRunnerLease: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newRebootFixture(t, tc.setup)
			rebootproof.RequireUnpublished(t, fixture.td)
			rebootrelease.RequireBusy(t, fixture.successor, &fixture.req)
			before := taskfiles.Snapshot(t, fixture.td.Dir)

			if err := taskpriortermination.PredecessorTerminated(fixture.root, fixture.td, &fixture.req, rebootSupervisorOptions(fixture)); err == nil {
				t.Fatal("predecessor without closed lifetime and released runner lease was accepted")
			}
			rebootrelease.RequireBusy(t, fixture.successor, &fixture.req)
			rebootproof.RequireUnpublished(t, fixture.td)
			taskfiles.RequireUnchanged(t, before)
		})
	}
}

// The third reported reboot had no provider.ref.json but an immutable
// requested PriorSession. That recorded input is the session reference, bound
// to the immediate predecessor rather than the inherited ancestor.
func TestContinuationPriorUsesRecordedInputWhenRebootPredecessorHasNoIdentity(t *testing.T) {
	t.Parallel()
	fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Stage: rebootjournal.ClosedPreviousBoot})
	rebootjournal.RequireClosed(t, fixture.td)
	rebootproof.RequireUnpublished(t, fixture.td)
	before := taskfiles.Snapshot(t, fixture.td.Dir)

	prior, err := tasksessionref.ContinuationPrior(fixture.td, &fixture.req)
	want := taskspec.PriorSession{Provider: fixture.req.Provider, ConversationID: fixture.req.PriorSession.ConversationID, PredecessorTaskID: fixture.req.TaskID}
	if err != nil || prior == nil || *prior != want || prior.PredecessorTaskID == testPriorSession().PredecessorTaskID {
		t.Fatalf("recorded-input prior = %+v err=%v, want %+v", prior, err, want)
	}
	if err = taskpriortermination.PredecessorTerminated(fixture.root, fixture.td, &fixture.req, rebootSupervisorOptions(fixture)); err != nil {
		t.Fatalf("reboot-closed predecessor without identity was not released: %v", err)
	}
	if err = fixture.successor.ClaimSession(fixture.req.Provider, prior.ConversationID); err != nil {
		t.Fatalf("successor could not claim the recorded-input session: %v", err)
	}
	if _, err = os.Lstat(filepath.Join(fixture.td.Dir, "provider.ref.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recorded input fabricated an observed provider identity: %v", err)
	}
	rebootproof.RequireUnpublished(t, fixture.td)
	taskfiles.RequireUnchanged(t, before)
}

func TestContinuationPriorRefusesFreshPredecessorWithoutIdentity(t *testing.T) {
	t.Parallel()
	fixture := newRebootFixture(t, rebootrunner.Setup{Stage: rebootjournal.ClosedPreviousBoot})
	prior, err := tasksessionref.ContinuationPrior(fixture.td, &fixture.req)
	if !errors.Is(err, os.ErrNotExist) || prior != nil {
		t.Fatalf("fresh predecessor without identity produced prior=%+v err=%v, want not-exist refusal", prior, err)
	}
}

// Only genuine absence of provider.ref.json permits recorded input. Every
// present-but-invalid record or missing prepared dependency stays a refusal.
func TestContinuationPriorNeverFallsBackFromInvalidIdentity(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		damage func(*testing.T, *rebootFixture)
	}{
		{name: "malformed", damage: func(t *testing.T, fixture *rebootFixture) {
			testfile.Write(t, filepath.Join(fixture.td.Dir, "provider.ref.json"), []byte("{"))
		}},
		{name: "mismatched conversation", damage: func(t *testing.T, fixture *rebootFixture) { rebootidentity.Mismatch(t, fixture.td, &fixture.req) }},
		{name: "replaced by directory", damage: func(t *testing.T, fixture *rebootFixture) {
			if err := os.Mkdir(filepath.Join(fixture.td.Dir, "provider.ref.json"), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "replaced by dangling symlink", damage: func(t *testing.T, fixture *rebootFixture) {
			if err := os.Symlink(filepath.Join(t.TempDir(), "missing"), filepath.Join(fixture.td.Dir, "provider.ref.json")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "missing prepared metadata", damage: func(t *testing.T, fixture *rebootFixture) {
			if err := os.Remove(filepath.Join(fixture.td.Dir, "meta.json")); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Stage: rebootjournal.ClosedPreviousBoot})
			tc.damage(t, fixture)
			prior, err := tasksessionref.ContinuationPrior(fixture.td, &fixture.req)
			if err == nil || prior != nil {
				t.Fatalf("invalid identity fell back to recorded input: prior=%+v err=%v", prior, err)
			}
			rebootrelease.RequireBusy(t, fixture.successor, &fixture.req)
		})
	}
}

// A closed native lifetime is interruption handoff proof only when the turn
// published nothing. These tests add publication evidence to the reboot
// fixture's production stores and drive the real continue, status, collect,
// and predecessor-resolution consumers.

func sealedRebootSetup() rebootrunner.Setup {
	return rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true, Seal: true}
}

func rebootContinue(t *testing.T, fixture *rebootFixture) (commandResult, controlresponse.Envelope) {
	t.Helper()
	result := continueTask(Arguments{Values: commandinput.Values{Root: fixture.root, TaskID: fixture.req.TaskID, Config: taskrequest.TaskConfig{Budget: "1m"}}}, rebootDependencies(t, fixture))
	var output bytes.Buffer
	if err := responsejson.WriteResponse(&output, "continue", &result.response, result.err); err != nil {
		t.Fatal(err)
	}
	var decoded controlresponse.Envelope
	if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	return result, decoded
}

// requireRebootContinueRefused runs the public continue command and requires
// the existing resolve-predecessor refusal envelope with no successor task.
func requireRebootContinueRefused(t *testing.T, fixture *rebootFixture, state string) {
	t.Helper()
	result, decoded := rebootContinue(t, fixture)
	if result.code != 1 || decoded.TaskRecord != "not_created" || decoded.Failure == nil || decoded.Failure.Stage != "resolve-predecessor" || decoded.Failure.Code != "continuation_unavailable" || decoded.Failure.NextAction != "stop_and_report" {
		t.Fatalf("continue over %s = code %d err=%v %+v", state, result.code, result.err, decoded)
	}
	rebootproof.RequireOutcomeUnavailable(t, "continue", result.err)
	if _, err := os.Lstat(filepath.Join(filepath.Dir(fixture.td.Dir), decoded.TaskID)); decoded.TaskID == "" || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("refused continue left successor %q: %v", decoded.TaskID, err)
	}
}

// requireRebootResolutionRefused calls ResolvePredecessor directly and
// requires the outcome-unavailable refusal without a prior session.
func requireRebootResolutionRefused(t *testing.T, fixture *rebootFixture, state string) {
	t.Helper()
	request, options := rebootContinuationAdmission(t, fixture)
	prior, err := taskpriorresolution.ResolvePredecessor(fixture.store, options, request, fixture.req.TaskID)
	if prior != nil {
		t.Fatalf("ResolvePredecessor returned prior %+v for %s", prior, state)
	}
	rebootproof.RequireOutcomeUnavailable(t, "ResolvePredecessor", err)
}

// collectSealedRebootOutcome publishes the sealed predecessor through the
// public collect command and returns the durable outcome it committed.
func collectSealedRebootOutcome(t *testing.T, fixture *rebootFixture) *taskoutcome.OutcomeRecord {
	t.Helper()
	// The fixture predicate is in the default registry, as for any sealed task.
	collected := collect(Arguments{Values: commandinput.Values{Root: fixture.root, TaskID: fixture.req.TaskID}}, storeDependencies{})
	if collected.code != 0 || collected.response.Publication != task.PublicationCommitted.String() || collected.response.Outcome == nil {
		t.Fatalf("collect sealed predecessor = code %d err=%v %+v", collected.code, collected.err, collected.response)
	}
	inspection, err := fixture.td.Inspect()
	if err != nil || inspection.Outcome == nil {
		t.Fatalf("collected outcome = %+v err=%v", inspection, err)
	}
	return inspection.Outcome
}

// requireTerminalRebootContinuation requires ResolvePredecessor to admit the
// collected predecessor and return its session.
func requireTerminalRebootContinuation(t *testing.T, fixture *rebootFixture) {
	t.Helper()
	request, options := rebootContinuationAdmission(t, fixture)
	prior, err := taskpriorresolution.ResolvePredecessor(fixture.store, options, request, fixture.req.TaskID)
	if err != nil || prior.ConversationID != fixture.req.PriorSession.ConversationID || prior.PredecessorTaskID != fixture.req.TaskID {
		t.Fatalf("terminal continuation after collect = %+v err=%v", prior, err)
	}
}

func TestContinueCollectsSealedRebootPredecessorFirst(t *testing.T) {
	t.Parallel()
	fixture := newRebootFixture(t, sealedRebootSetup())
	rebootproof.RequireSealed(t, fixture.td, fixture.successor, &fixture.req)
	before := taskfiles.Snapshot(t, fixture.td.Dir)

	requireRebootContinueRefused(t, fixture, "sealed uncollected predecessor")
	rebootrelease.RequireNone(t, fixture.store.Root, &fixture.req, fixture.successor)
	taskfiles.RequireUnchanged(t, before)

	outcome := collectSealedRebootOutcome(t, fixture)
	requireTerminalRebootContinuation(t, fixture)
	rebootrelease.RequireDigest(t, fixture.store.Root, &fixture.req, fixture.successor, outcome.EvidenceSHA256)
}

func TestPredecessorResolutionRefusesSealedRebootPredecessor(t *testing.T) {
	t.Parallel()
	t.Run("predecessor terminated", func(t *testing.T) {
		fixture := newRebootFixture(t, sealedRebootSetup())
		rebootproof.RequireSealed(t, fixture.td, fixture.successor, &fixture.req)
		before := taskfiles.Snapshot(t, fixture.td.Dir)
		rebootproof.RequireOutcomeUnavailable(t, "PredecessorTerminated", taskpriortermination.PredecessorTerminated(fixture.root, fixture.td, &fixture.req, rebootSupervisorOptions(fixture)))
		rebootrelease.RequireNone(t, fixture.store.Root, &fixture.req, fixture.successor)
		taskfiles.RequireUnchanged(t, before)
	})
	t.Run("resolve predecessor", func(t *testing.T) {
		fixture := newRebootFixture(t, sealedRebootSetup())
		rebootproof.RequireSealed(t, fixture.td, fixture.successor, &fixture.req)
		before := taskfiles.Snapshot(t, fixture.td.Dir)
		requireRebootResolutionRefused(t, fixture, "a sealed uncollected predecessor")
		rebootrelease.RequireNone(t, fixture.store.Root, &fixture.req, fixture.successor)
		taskfiles.RequireUnchanged(t, before)
	})
}

// This is a defensive orphan-payload fault state, not a normal provider
// sequence: result.txt exists without provider.exit or outcome.json. Inspect
// reports it as pending publication, so it is never an interruption. Without a
// seal, collect cannot publish it either; every continuation consumer refuses.
func TestOrphanPayloadRebootPredecessorIsNeverHandedOff(t *testing.T) {
	t.Parallel()
	fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true})
	testfile.Write(t, filepath.Join(fixture.td.Dir, "result.txt"), []byte("answer\n"))
	rebootproof.RequireOrphan(t, fixture.td, fixture.successor, &fixture.req)
	before := taskfiles.Snapshot(t, fixture.td.Dir)

	offer, err := taskofferread.ObserveTimeoutContinuation(fixture.root, fixture.td, &fixture.req, &fixture.meta, rebootDependencies(t, fixture).Catalog)
	if err != nil || offer != nil {
		t.Fatalf("orphan payload observation offer = %+v err=%v, want none", offer, err)
	}
	rebootproof.RequireOutcomeUnavailable(t, "PredecessorTerminated", taskpriortermination.PredecessorTerminated(fixture.root, fixture.td, &fixture.req, rebootSupervisorOptions(fixture)))
	requireRebootResolutionRefused(t, fixture, "an orphan payload")
	requireRebootContinueRefused(t, fixture, "orphan payload")
	rebootrelease.RequireNone(t, fixture.store.Root, &fixture.req, fixture.successor)
	taskfiles.RequireUnchanged(t, before)
}

// Observation keeps the interruption offer for unpublished turns only.
func TestStatusOffersInterruptionOnlyWithoutPublication(t *testing.T) {
	t.Parallel()
	sealed := newRebootFixture(t, sealedRebootSetup())
	observed := rebootStatus(t, sealed)
	if observed.code != 0 || observed.err != nil || observed.response.Status == "interrupted" || observed.response.Continuation != nil || observed.response.Failure != nil {
		t.Fatalf("status over sealed predecessor = code %d err=%v %+v", observed.code, observed.err, observed.response)
	}
	offer, err := taskofferread.ObserveTimeoutContinuation(sealed.root, sealed.td, &sealed.req, &sealed.meta, rebootDependencies(t, sealed).Catalog)
	if err != nil || offer != nil {
		t.Fatalf("sealed observation offer = %+v err=%v, want none", offer, err)
	}
	rebootrelease.RequireNone(t, sealed.store.Root, &sealed.req, sealed.successor)

	unsealed := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true})
	offer, err = taskofferread.ObserveTimeoutContinuation(unsealed.root, unsealed.td, &unsealed.req, &unsealed.meta, rebootDependencies(t, unsealed).Catalog)
	if err != nil || offer == nil || offer.Cause != taskresumption.ContinuationInterrupted || !offer.Resumable {
		t.Fatalf("unsealed observation offer = %+v err=%v, want resumable interruption", offer, err)
	}
}

// The unsealed interruption handoff still releases with the preferred
// closure witness: the empty-scope termination record.
func TestRebootInterruptionReleasesWithClosureWitness(t *testing.T) {
	t.Parallel()
	fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot})
	rebootproof.RequireClosedPreconditions(t, fixture.td, &fixture.req)
	evidence, err := lifetimeread.LoadEvidence(t.Context(), fixture.td)
	if err != nil {
		t.Fatal(err)
	}
	if err = taskpriortermination.PredecessorTerminated(fixture.root, fixture.td, &fixture.req, rebootSupervisorOptions(fixture)); err != nil {
		t.Fatalf("unsealed closed predecessor was refused: %v", err)
	}
	rebootrelease.RequireDigest(t, fixture.store.Root, &fixture.req, fixture.successor, rebootrelease.Digest(t, evidence.Termination))
}

func TestHeldRunnerLeaseBlocksRebootInterruption(t *testing.T) {
	t.Parallel()
	fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true, HoldRunnerLease: true})
	before := taskfiles.Snapshot(t, fixture.td.Dir)
	if err := taskpriortermination.PredecessorTerminated(fixture.root, fixture.td, &fixture.req, rebootSupervisorOptions(fixture)); !errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("held runner lease = %v, want %v", err, task.ErrSessionBusy)
	}
	offer, err := taskofferread.ObserveTimeoutContinuation(fixture.root, fixture.td, &fixture.req, &fixture.meta, rebootDependencies(t, fixture).Catalog)
	if err != nil || offer != nil {
		t.Fatalf("held runner lease observation offer = %+v err=%v, want none", offer, err)
	}
	result, decoded := rebootContinue(t, fixture)
	if result.code != 1 || !errors.Is(result.err, task.ErrSessionBusy) || decoded.TaskRecord != "not_created" || decoded.Failure == nil || decoded.Failure.Stage != "resolve-predecessor" || decoded.Failure.Code != "continuation_unavailable" {
		t.Fatalf("continue with held runner lease = code %d err=%v %+v", result.code, result.err, decoded)
	}
	rebootrelease.RequireNone(t, fixture.store.Root, &fixture.req, fixture.successor)
	taskfiles.RequireUnchanged(t, before)
}

// A valid budget stop is checked first and keeps its own handoff digest even
// when the lifetime also closed.
func TestBudgetStopHandoffPrecedesClosedLifetime(t *testing.T) {
	t.Parallel()
	fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot})
	rebootstop.Record(t, fixture.td, "budget", "budget")
	records, err := fixture.td.ReadStopRecords()
	if err != nil || len(records) != 1 || records[0].Observation == nil || !records[0].Observation.Terminated {
		t.Fatalf("budget stop records = %+v err=%v", records, err)
	}
	if err = taskpriortermination.PredecessorTerminated(fixture.root, fixture.td, &fixture.req, rebootSupervisorOptions(fixture)); err != nil {
		t.Fatalf("budget-stopped closed predecessor was refused: %v", err)
	}
	rebootrelease.RequireDigest(t, fixture.store.Root, &fixture.req, fixture.successor, rebootrelease.Digest(t, records[0].Observation))
}

// Malformed evidence surfaces its concrete fault in observation and admission
// and never hands off the session. A sealed turn is never an interruption, yet
// its malformed closure still fails reconciliation explicitly.
func TestMalformedRebootEvidenceIsReportedNotHandedOff(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		seal bool
		file string
		want error
	}{
		{name: "malformed seal", file: "provider.exit", want: task.ErrEvidenceFault},
		{name: "malformed outcome", file: "outcome.json", want: task.ErrInvariantFault},
		{name: "malformed closure", file: filepath.Join("lifetime", "terminated.json"), want: task.ErrEvidenceFault},
		{name: "sealed with malformed closure", seal: true, file: filepath.Join("lifetime", "terminated.json"), want: task.ErrEvidenceFault},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true, Seal: tc.seal})
			testfile.Write(t, filepath.Join(fixture.td.Dir, tc.file), []byte("{"))
			before := taskfiles.Snapshot(t, fixture.td.Dir)
			if observed := rebootStatus(t, fixture); observed.code != 1 || observed.err == nil || observed.response.Status == "interrupted" {
				t.Fatalf("status = code %d err=%v %+v, want concrete fault", observed.code, observed.err, observed.response)
			}
			if err := taskpriortermination.PredecessorTerminated(fixture.root, fixture.td, &fixture.req, rebootSupervisorOptions(fixture)); !errors.Is(err, tc.want) {
				t.Fatalf("PredecessorTerminated = %v, want %v", err, tc.want)
			}
			result, decoded := rebootContinue(t, fixture)
			if result.code == 0 || result.err == nil || decoded.TaskRecord != "not_created" {
				t.Fatalf("continue = code %d err=%v %+v, want refusal", result.code, result.err, decoded)
			}
			rebootrelease.RequireNone(t, fixture.store.Root, &fixture.req, fixture.successor)
			taskfiles.RequireUnchanged(t, before)
		})
	}
}

// TestStatusRecoversNativeIntentOnlyGuardianFailure composes a production
// guardian whose scope factory fails after persisting its native intent
// with the public status command. Only the Pueue transport is a fixture; the
// plan, boot identity, records, owner lease, and recovery are production code.
func TestStatusRecoversNativeIntentOnlyGuardianFailure(t *testing.T) {
	fixture := newRebootFixture(t, rebootrunner.Setup{Stage: rebootjournal.None})
	td := fixture.td
	runErr, scopeAttempted := nativeintent.Guardian(t, td, fixture.store.RootID, fixture.req.TaskID, fixture.runner)
	if !errors.Is(runErr, nativeintent.ErrScope) || !scopeAttempted {
		t.Fatalf("guardian error = %v scopeAttempted=%t, want scope factory sentinel", runErr, scopeAttempted)
	}
	intent := nativeintent.RequireOnly(t, td, fixture.store.RootID, fixture.req.TaskID)
	if _, err := guardianclosure.ReadClosureProof(t.Context(), td); !errors.Is(err, guardianclosure.ErrProofPending) {
		t.Fatalf("intent-only closure proof before status = %v, want %v", err, guardianclosure.ErrProofPending)
	}
	before := taskfiles.Snapshot(t, td.Dir)

	first := requireNativeIntentInterruptedStatus(t, fixture)
	taskfiles.RequireUnchanged(t, before)
	nativeintent.RequireRecovered(t, td, intent)
	recovered := taskfiles.Snapshot(t, td.Dir)

	// A repeat observation is stable: same envelope, no record rewritten.
	second := requireNativeIntentInterruptedStatus(t, fixture)
	taskfiles.RequireUnchanged(t, recovered)
	if len(recovered) != len(taskfiles.Snapshot(t, td.Dir)) {
		t.Fatal("repeat status observation added task records")
	}
	firstJSON, firstErr := json.Marshal(first)
	secondJSON, secondErr := json.Marshal(second)
	if firstErr != nil || secondErr != nil || string(firstJSON) != string(secondJSON) {
		t.Fatalf("repeat status differs:\nfirst  %s\nsecond %s\nerrors %v %v", firstJSON, secondJSON, firstErr, secondErr)
	}
}

func requireNativeIntentInterruptedStatus(t *testing.T, fixture *rebootFixture) controlresponse.Envelope {
	t.Helper()
	code, response := runRebootStatusJSON(t, fixture)
	if code != 0 || response.Status != "interrupted" || response.Liveness != task.LivenessEnded.String() || response.Publication != task.PublicationUnknown.String() {
		t.Fatalf("status = code %d %+v, want interrupted/ended/publication unknown", code, response)
	}
	if response.Outcome != nil || response.Payload != nil || response.Pending != nil {
		t.Fatalf("status promised a result: %+v", response)
	}
	continuation := response.Continuation
	if continuation == nil || continuation.Resumable || continuation.ContinueCommand != "" || continuation.PredecessorID != fixture.req.TaskID {
		t.Fatalf("status continuation = %+v, want non-resumable predecessor %s", continuation, fixture.req.TaskID)
	}
	failure := response.Failure
	if failure == nil || failure.Code != "task_interrupted" || failure.NextAction != "stop_and_report" {
		t.Fatalf("status failure = %+v, want task_interrupted/stop_and_report", failure)
	}
	rebootproof.RequireUnpublished(t, fixture.td)
	return response
}

const (
	healthyStatusCommands     = "A status\nA status\nA status\n"
	staleRepairStatusCommands = "A status\nA status\nA status\nA status\n"
	// preparationStatusCommands ends at the repair scan: the task
	// observation never started.
	preparationStatusCommands = "A status\nA status\nA status\n"
)

// Pure preparation uncertainty observed no queue row, but the local durable
// records still own the interruption or timeout offer. Status keeps the
// in-flight repair scan pending beside that offer, exits zero, and does not
// invent supervisor or admission facts.
func TestStatusPreparationInFlightUncertaintyKeepsLocalContinuation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		stage      rebootjournal.Stage
		budgetStop bool
		wantStatus string
	}{
		{name: "closed lifetime", stage: rebootjournal.ClosedPreviousBoot, wantStatus: "interrupted"},
		{name: "budget stop", stage: rebootjournal.ClosedPreviousBoot, budgetStop: true, wantStatus: "timed_out"},
		{name: "budget closure", stage: rebootjournal.ClosedBudget, wantStatus: "timed_out"},
		{name: "no local offer", stage: rebootjournal.None},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: tc.stage, LaunchEnvironment: true})
			if tc.budgetStop {
				rebootstop.Record(t, fixture.td, "budget", "budget")
			}
			control := requireRepairScanOrdinal(t, fixture)
			requireControlOffer(t, control, tc.wantStatus)
			receipt := queuedrepair.RemoveSole(t, queuedrepair.Directory(fixture.root))
			before := taskfiles.Snapshot(t, fixture.td.Dir)
			testfile.Write(t, fixture.commandLog, nil)
			synctest.Test(t, func(t *testing.T) {
				gate := newSupervisorStatusGate(t, repairscan.StatusOrdinal)
				// Only new observer clients transfer pending cleanup. The daemon
				// creator retains its captured options and sole Wait ownership.
				fixture.options.WaitForPendingClose = false
				fixture.options.Observer = gate.observe

				code, response := runRebootStatusJSON(t, fixture)
				gate.requireStillHeld(t)
				requireRepairReceiptUnpublished(t, fixture, receipt)
				if code != 0 || !strings.Contains(response.Error, queueprotocol.ErrInFlight.Error()) {
					t.Fatalf("status = code %d error=%q, want exit 0 retaining %q", code, response.Error, queueprotocol.ErrInFlight)
				}
				requirePreparationPendingOnly(t, response)
				requirePreparationOffer(t, fixture, control, response, tc.wantStatus)
			})
			// The held child appends its own log line after Start, so the exact
			// command log is complete only once the gate cleanup has joined that
			// command's completion inside the finished bubble.
			requireReadOnlyPreparation(t, fixture, receipt, preparationStatusCommands)
			taskfiles.RequireUnchanged(t, before)
		})
	}
}

// A concrete preparation fault stays the authoritative result even when it is
// joined with ErrUnknown: status exits 1 and reports no offer, guidance, or
// pending command.
func TestStatusPreparationConcreteFaultSuppressesUncertaintyContinuation(t *testing.T) {
	t.Parallel()
	malformed := []byte("{")
	var decodeProbe struct{}
	decodeErr := json.Unmarshal(malformed, &decodeProbe)
	if decodeErr == nil {
		t.Fatal("fixture bytes are not malformed JSON")
	}
	for _, tc := range []struct {
		name         string
		inject       func(*testing.T, *rebootFixture, string)
		wantCommands string
		diagnostics  []string
		namedRecord  bool
	}{
		{
			name: "malformed repair scan",
			inject: func(t *testing.T, fixture *rebootFixture, _ string) {
				repairscan.Inject(t, fixture.statusPath, &fixture.options, malformed)
			},
			wantCommands: preparationStatusCommands,
			diagnostics:  []string{queueprotocol.ErrUnknown.Error(), commandstatus.ErrStatusOperational.Error()},
		},
		{
			name: "malformed repair receipt",
			inject: func(t *testing.T, fixture *rebootFixture, receipt string) {
				testfile.Write(t, filepath.Join(queuedrepair.Directory(fixture.root), receipt), malformed)
			},
			wantCommands: "A status\nA status\n",
			diagnostics:  []string{"evidence_unreadable"},
			namedRecord:  true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := newRebootFixture(t, rebootrunner.Setup{Prior: testPriorSession(), Identity: true, Stage: rebootjournal.ClosedPreviousBoot, LaunchEnvironment: true})
			requireControlOffer(t, requireRepairScanOrdinal(t, fixture), "interrupted")
			receipt := queuedrepair.RemoveSole(t, queuedrepair.Directory(fixture.root))
			tc.inject(t, fixture, receipt)
			before := taskfiles.Snapshot(t, fixture.td.Dir)
			testfile.Write(t, fixture.commandLog, nil)

			code, response := runRebootStatusJSON(t, fixture)
			requireFaultedStatusResponse(t, code, response, tc.diagnostics...)
			if tc.namedRecord {
				statusfact.Require(t, response, controlresponse.ControlFact{ResourceKind: "root", ResourceID: fixture.store.RootID, FactKind: "evidence_record", Name: receipt, ReasonCode: "evidence_unreadable", NextAction: "inspect_evidence"})
				if strings.Contains(response.Error, decodeErr.Error()) {
					t.Fatal("status published the unrestricted decoder cause")
				}
			}
			if response.Pending != nil || response.Supervisor != nil {
				t.Fatalf("faulted status pending=%+v supervisor=%+v, want neither", response.Pending, response.Supervisor)
			}
			if commands := string(testfile.Read(t, fixture.commandLog)); commands != tc.wantCommands {
				t.Fatalf("faulted preparation commands = %q, want %q", commands, tc.wantCommands)
			}
			taskfiles.RequireUnchanged(t, before)
		})
	}
}

// requireRepairScanOrdinal is the control fixture for the repair-scan status
// ordinal. It returns the unheld stale-receipt status response.
func requireRepairScanOrdinal(t *testing.T, fixture *rebootFixture) controlresponse.Envelope {
	t.Helper()
	testfile.Write(t, fixture.commandLog, nil)
	if code, _ := runRebootStatusJSON(t, fixture); code != 0 {
		t.Fatalf("healthy control status exit = %d, want 0", code)
	}
	if commands := string(testfile.Read(t, fixture.commandLog)); commands != healthyStatusCommands {
		t.Fatalf("healthy control commands = %q, want %q", commands, healthyStatusCommands)
	}
	receipt := queuedrepair.RemoveSole(t, queuedrepair.Directory(fixture.root))
	testfile.Write(t, fixture.commandLog, nil)
	code, response := runRebootStatusJSON(t, fixture)
	if code != 0 || response.Error != "" || response.Pending != nil {
		t.Fatalf("stale-receipt control status = code %d %+v, want a clean exit 0", code, response)
	}
	if commands := string(testfile.Read(t, fixture.commandLog)); commands != staleRepairStatusCommands {
		t.Fatalf("stale-receipt control commands = %q, want %q", commands, staleRepairStatusCommands)
	}
	if names := queuedrepair.ReceiptNames(t, queuedrepair.Directory(fixture.root)); len(names) != 1 || names[0] != receipt {
		t.Fatalf("repair control receipts = %q, want republished %q", names, receipt)
	}
	return response
}

func requireControlOffer(t *testing.T, control controlresponse.Envelope, wantStatus string) {
	t.Helper()
	if control.Status != wantStatus || (control.Continuation != nil) != (wantStatus != "") {
		t.Fatalf("control status = %q continuation=%+v, want %q", control.Status, control.Continuation, wantStatus)
	}
	if wantStatus != "" && !control.Continuation.Resumable {
		t.Fatalf("control continuation = %+v, want resumable", control.Continuation)
	}
}

// requirePreparationPendingOnly proves the uncertain response reports the
// in-flight command and no queue-derived supervisor or admission fact.
func requirePreparationPendingOnly(t *testing.T, response controlresponse.Envelope) {
	t.Helper()
	if response.Pending == nil || response.Pending.Kind != string(taskprojected.PendingSupervisor) {
		t.Fatalf("status pending = %+v, want %s", response.Pending, taskprojected.PendingSupervisor)
	}
	if response.Supervisor != nil || response.Admission != task.AdmissionUnknown.String() || response.Liveness != task.LivenessUndetermined.String() {
		t.Fatalf("status invented queue facts: supervisor=%+v admission=%q liveness=%q", response.Supervisor, response.Admission, response.Liveness)
	}
	if response.Outcome != nil || response.Payload != nil || response.Publication != task.PublicationUnknown.String() {
		t.Fatalf("status invented publication: outcome=%+v payload=%+v publication=%q", response.Outcome, response.Payload, response.Publication)
	}
}

// requirePreparationOffer checks that the uncertain response carries exactly
// the continuation and guidance the healthy control derived from local records.
func requirePreparationOffer(t *testing.T, fixture *rebootFixture, control, response controlresponse.Envelope, wantStatus string) {
	t.Helper()
	if response.Status != wantStatus {
		t.Fatalf("status = %q, want %q", response.Status, wantStatus)
	}
	switch wantStatus {
	case "":
		if response.Continuation != nil || response.Failure != nil {
			t.Fatalf("status without local evidence offered continuation=%+v failure=%+v", response.Continuation, response.Failure)
		}
		return
	case "interrupted":
		failure := response.Failure
		if failure == nil || failure.Code != "task_interrupted" || failure.Stage != "status" || failure.NextAction != "continue_task" {
			t.Fatalf("status failure = %+v, want task_interrupted/continue_task", failure)
		}
	default:
		if response.Failure != nil {
			t.Fatalf("%s status failure = %+v, want none", wantStatus, response.Failure)
		}
	}
	interruptproof.Continuation(t, fixture.req.TaskID, response, "observed", true)
	if *response.Continuation != *control.Continuation {
		t.Fatalf("uncertain continuation = %+v, want control %+v", response.Continuation, control.Continuation)
	}
}

// requireReadOnlyPreparation proves the held repair scan was the last command,
// no queue mutation ran, and no repair receipt was published. Call it only
// after the held command has completed.
func requireReadOnlyPreparation(t *testing.T, fixture *rebootFixture, receipt, wantCommands string) {
	t.Helper()
	if commands := string(testfile.Read(t, fixture.commandLog)); commands != wantCommands {
		t.Fatalf("preparation commands = %q, want %q", commands, wantCommands)
	}
	requireRepairReceiptUnpublished(t, fixture, receipt)
}

func requireRepairReceiptUnpublished(t *testing.T, fixture *rebootFixture, receipt string) {
	t.Helper()
	for _, name := range queuedrepair.ReceiptNames(t, queuedrepair.Directory(fixture.root)) {
		if name == receipt {
			t.Fatalf("status published repair receipt %s without a completed scan", receipt)
		}
	}
}
