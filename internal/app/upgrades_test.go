package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/providerinstall"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recheckrecords"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordedrun"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/scratchdir"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/successorproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskimage"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradeevidence"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradetarget"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	tasktaskmeta "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec/envsnapshot"
)

// predecessorProfile admits the predecessor through the production catalog's
// stored-predicate preparation, so its launch contract is the one a real task
// recorded under source. OpenCode's fresh admission is ACP, so its sources are
// reconstructed from a coherent historical run record instead.
func (f *outputUpgradeFixture) predecessorProfile(t *testing.T) PreparedProfile {
	t.Helper()
	c := f.testCase
	if c.Provider == upgradetarget.OpenCode {
		return recordedrun.Profile(t, f.deps.Catalog, f.request, c.Revision, c.Source, f.deps.Environment)
	}
	fresh, err := f.deps.Catalog.Candidate(f.request, f.deps.Environment)
	if err != nil {
		t.Fatalf("current candidate: %v", err)
	}
	freshProfile, err := fresh.Admit()
	if err != nil {
		t.Fatalf("current admission: %v", err)
	}
	seed := tasktaskmeta.NewMeta(f.request, freshProfile, f.supervisor.Binding(), f.runner, metarecord.RunnerOwnershipManaged, upgradetarget.Build)
	seed.Predicate = c.Source
	existing, err := f.deps.Catalog.ExistingCandidate(f.request, seed, f.deps.Environment)
	if err != nil {
		t.Fatalf("stored-predicate candidate: %v", err)
	}
	profile, err := existing.Admit()
	if err != nil {
		t.Fatalf("stored-predicate admission: %v", err)
	}
	return profile
}

type outputUpgradeEntryPoint struct {
	name string
	run  func(*outputUpgradeFixture) commandResult
}

func outputUpgradeEntryPoints() []outputUpgradeEntryPoint {
	return []outputUpgradeEntryPoint{
		{name: "continue --task", run: func(f *outputUpgradeFixture) commandResult {
			return continueTask(Arguments{Values: commandinput.Values{Config: taskrequest.TaskConfig{Budget: "1m"}, Root: f.root, TaskID: upgradetarget.PredecessorID, PueueConfig: f.supervisor.Binding().ConfigPath}}, f.deps)
		}},
		{name: "dispatch --resume-task", run: func(f *outputUpgradeFixture) commandResult {
			return dispatch(Arguments{Values: commandinput.Values{Root: f.root, Provider: f.testCase.Provider, Cwd: f.workspace, BriefBytes: []byte("follow-up brief"), ResumeTask: upgradetarget.PredecessorID, PueueConfig: f.supervisor.Binding().ConfigPath, Config: f.testCase.RequestedConfig()}}, f.deps)
		}},
	}
}

func TestContinuationSuccessorsReceiveCurrentOutputPredicate(t *testing.T) {
	for _, testCase := range upgradetarget.SameWire(upgradetarget.Sources(t)) {
		for _, entry := range outputUpgradeEntryPoints() {
			t.Run(testCase.Name+"/"+entry.name, func(t *testing.T) {
				t.Parallel()
				runOutputUpgradeScenario(t, testCase, entry)
			})
		}
	}
}

// TestContinuationOfCurrentPredicatePublishesItsCurrentAnswer runs the same
// public scenario for predecessors already admitted under each current target.
// It proves the scenario's success path is satisfiable, so the source cases
// above fail only if the successor keeps the old predicate.
func TestContinuationOfCurrentPredicatePublishesItsCurrentAnswer(t *testing.T) {
	for _, testCase := range upgradetarget.SameWire(upgradetarget.Controls(t)) {
		for _, entry := range outputUpgradeEntryPoints() {
			t.Run(testCase.Name+"/"+entry.name, func(t *testing.T) {
				t.Parallel()
				runOutputUpgradeScenario(t, testCase, entry)
			})
		}
	}
}

func runOutputUpgradeScenario(t *testing.T, testCase upgradetarget.Case, entry outputUpgradeEntryPoint) {
	t.Helper()
	fixture := newOutputUpgradeFixture(t, testCase)
	before := taskimage.Capture(t, fixture.root, upgradetarget.PredecessorID)
	result := entry.run(fixture)
	if result.code != 0 || result.err != nil || result.response.TaskRecord != "created" || result.response.TaskID == "" {
		t.Fatalf("%s did not create a successor: code=%d err=%v task_record=%q has_task_id=%t", entry.name, result.code, result.err, result.response.TaskRecord, result.response.TaskID != "")
	}
	request, meta := readOutputUpgradeTask(t, fixture, result.response.TaskID)
	successorproof.Identity(t, fixture.testCase, fixture.session, request, meta)
	if !meta.Predicate.Equal(testCase.Target) {
		t.Errorf("successor persisted %+v, want the current compatible predicate %+v", meta.Predicate, testCase.Target)
	}
	assertOutputUpgradeSuccessorCollection(t, fixture, result.response.TaskID, request, meta)
	if after := taskimage.Capture(t, fixture.root, upgradetarget.PredecessorID); !taskimage.Equal(before, after) {
		t.Error("predecessor bytes changed while creating its successor")
	}
}

func readOutputUpgradeTask(t *testing.T, f *outputUpgradeFixture, id string) (taskspec.TaskRecord, metarecord.MetaRecord) {
	t.Helper()
	store, err := openStore(f.root, f.deps.storeDependencies(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	td, err := store.OpenTask(id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	request, meta, err := td.PreparedRecords()
	if err != nil || request == nil || meta == nil {
		t.Fatalf("successor records: request present=%t meta present=%t err=%v", request != nil, meta != nil, err)
	}
	return *request, *meta
}

// assertOutputUpgradeSuccessorCollection rebuilds the persisted successor
// through the production matcher, seals native follow-up evidence under the
// persisted predicate, and collects it.
func assertOutputUpgradeSuccessorCollection(t *testing.T, f *outputUpgradeFixture, id string, request taskspec.TaskRecord, meta metarecord.MetaRecord) {
	t.Helper()
	profile, err := prepareMatchedProfile(f.deps, f.root, request, meta)
	if err != nil {
		t.Fatalf("persisted successor does not rebuild: %v", err)
	}
	if !profile.Plan.Predicate.Equal(f.testCase.Target) {
		t.Errorf("rebuilt successor predicate %+v, want %+v", profile.Plan.Predicate, f.testCase.Target)
	}
	successorproof.Launch(t, f.testCase, f.session, f.meta, profile, meta)
	store, err := openStore(f.root, f.deps.storeDependencies(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	td, err := store.OpenTask(id)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	upgradeevidence.RequireSuccessor(t, td, f.testCase, f.session, meta)
}

// outputUpgradeFixture is one hermetic state root holding a sealed, committed
// predecessor admitted under case.source, plus the production catalog and a
// finite external supervisor that records submissions without running a
// provider. Nothing here launches a provider, installs pueue, or signals a
// process.
type outputUpgradeFixture struct {
	testCase   upgradetarget.Case
	root       string
	workspace  string
	runner     string
	session    string
	supervisor *pueue.Client
	commandLog string
	deps       Dependencies
	request    taskspec.TaskRecord
	meta       metarecord.MetaRecord
}

func newOutputUpgradeFixture(t *testing.T, testCase upgradetarget.Case) *outputUpgradeFixture {
	t.Helper()
	fixture := initOutputUpgradeFixture(t, testCase)
	fixture.createPredecessor(t)
	return fixture
}

// initOutputUpgradeFixture owns the fixture's resources for testCase: the
// state root, workspace, runner, recording supervisor (closed on cleanup),
// provider-only HOME and PATH, and the case's catalog dependencies. Its
// partial postcondition is that no store or predecessor exists yet: request,
// meta and session are unset until the caller creates its predecessor.
func initOutputUpgradeFixture(t *testing.T, testCase upgradetarget.Case) *outputUpgradeFixture {
	t.Helper()
	// Claude's native writable tree includes the system temp directory, so the
	// state root lives under the caller's home, as in the CCR continuation tests.
	userHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	fixture := &outputUpgradeFixture{
		testCase:  testCase,
		root:      filepath.Join(scratchdir.New(t, userHome, "delegation-output-upgrade-"), "state"),
		workspace: supervisorfixturepaths.CanonicalTempDir(t),
		runner:    filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run"),
	}
	// The supervisor captures its command environment when bound, so it is
	// created before the provider-only HOME and PATH snapshot is selected.
	var options pueue.Options
	fixture.supervisor, options, _, fixture.commandLog = newOrdinarySubmissionReceiptSupervisor(t)
	t.Cleanup(func() {
		if err := fixture.supervisor.Close(); err != nil {
			t.Error(err)
		}
	})
	options.ControlOwnerExecutable = applaunch.Executable(t)
	execfixture.WriteExecutable(t, fixture.runner, "#!/bin/sh\nexit 0\n")
	environment := providerinstall.Inert(t, testCase.Executable())
	fixture.deps = Dependencies{
		ResourceChecker:             resourcecheck.Clear(),
		Catalog:                     testCase.Catalog(t),
		SupervisorOptions:           options,
		InitialSupervisorExecutable: fixture.supervisor.Binding().ClientExecutable,
		RunnerExecutable:            fixture.runner,
		Environment:                 environment,
	}
	return fixture
}

func (f *outputUpgradeFixture) createPredecessor(t *testing.T) {
	t.Helper()
	store, err := taskdir.InitStoreWithPredicates(f.root, f.deps.Catalog.Registry())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	brief := []byte("principal brief")
	request, err := admissionrequest.BuildRequest(store.RootID, upgradetarget.PredecessorID, f.testCase.Provider, f.workspace, f.testCase.RequestedConfig(), brief, nil)
	if err != nil {
		t.Fatal(err)
	}
	f.request = request
	profile := f.predecessorProfile(t)
	if !profile.Plan.Predicate.Equal(f.testCase.Source) {
		t.Fatalf("predecessor was not admitted under its exact source %+v: %+v", f.testCase.Source, profile.Plan.Predicate)
	}
	meta := tasktaskmeta.NewMeta(request, profile, f.supervisor.Binding(), f.runner, metarecord.RunnerOwnershipManaged, upgradetarget.Build)
	f.meta = meta
	expected := filepath.Join(envsnapshot.Value(f.deps.Environment, "PATH"), f.testCase.Executable())
	if meta.ProviderExecutable != expected {
		t.Fatalf("predecessor executable %q, want fixture-owned %q", meta.ProviderExecutable, expected)
	}
	td, err := store.CreateTask(upgradetarget.PredecessorID, &request, brief, &meta)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	f.session, err = f.testCase.FreshSession(store.RootID, upgradetarget.PredecessorID)
	if err != nil {
		t.Fatal(err)
	}
	outcome := fixtureturn.WithSession(t, td, f.testCase.Provider, f.session, f.testCase.Source, upgradeevidence.Predecessor(f.testCase, f.session))
	if outcome.Verdict != task.VerdictCommitted {
		t.Fatalf("predecessor under %+v was not committed: %+v", f.testCase.Source, outcome)
	}
}

// TestContinuationLeavesPredecessorOutputPredicateFrozen proves the other half
// of the upgrade contract: the sealed predecessor keeps rebuilding under its
// exact source predicate, and that source keeps rejecting follow-up evidence.
func TestContinuationLeavesPredecessorOutputPredicateFrozen(t *testing.T) {
	registry := nativecatalog.New().Registry()
	for _, testCase := range upgradetarget.Sources(t) {
		t.Run(testCase.Name, func(t *testing.T) {
			t.Parallel()
			interpreter, err := registry.Resolve(testCase.Source)
			resolved := err == nil && interpreter != nil
			if matches := resolved && interpreter.Reference().Equal(testCase.Source); !matches {
				t.Fatalf("source %+v resolved an interpreter=%t, its reference matches the source=%t, err=%v", testCase.Source, resolved, matches, err)
			}
			fixture := newOutputUpgradeFixture(t, testCase)
			request, meta := readOutputUpgradeTask(t, fixture, upgradetarget.PredecessorID)
			profile, err := prepareMatchedProfile(fixture.deps, fixture.root, request, meta)
			if err != nil || !profile.Plan.Predicate.Equal(testCase.Source) || !meta.Predicate.Equal(testCase.Source) {
				t.Fatalf("predecessor rebuilt under %+v (stored %+v), err=%v, want its source %+v", profile.Plan.Predicate, meta.Predicate, err, testCase.Source)
			}
			// The shared recheck fixture seals native follow-up evidence under the
			// source and requires the original rejection to be published. A frozen
			// scoped source accepts the neutral cycle, so its fixture adds the
			// unknown content block only its current target accepts.
			recheckrecords.Rejected(t, registry, recheckrecords.Source{
				Provider: testCase.Provider, OpaqueContent: recheckrecords.Scoped(testCase.Source),
				Reference: testCase.Source, Target: testCase.Target,
			})
		})
	}
}

// TestOpenCodeHistoricalRunTargetPublishesWhatItsSourcesReject is the
// historical group's positive control. Each task is admitted from a coherent
// run record and seals the same repeated-step-start evidence: the run-v5 target
// publishes the principal answer, and every eligible v2-v4 source rejects it.
func TestOpenCodeHistoricalRunTargetPublishesWhatItsSourcesReject(t *testing.T) {
	cases := upgradetarget.Sources(t)
	for _, control := range upgradetarget.Controls(t) {
		if control.Provider == upgradetarget.OpenCode {
			t.Run(control.Mode, func(t *testing.T) {
				t.Parallel()
				requireOpenCodeHistoricalRunControl(t, control, cases)
			})
		}
	}
}

// requireOpenCodeHistoricalRunControl seals the control's target evidence
// under the run-v5 target and under each eligible source of the same mode.
func requireOpenCodeHistoricalRunControl(t *testing.T, control upgradetarget.Case, cases []upgradetarget.Case) {
	t.Helper()
	fixture := newOutputUpgradeFixture(t, control)
	stream := upgradeevidence.Successor(control, fixture.session)
	outcome, answer := sealOpenCodeHistoricalRun(t, fixture, strings.Repeat("b", 32), control.Target, stream)
	if outcome.Verdict != task.VerdictCommitted || answer != upgradeevidence.Answer {
		t.Fatalf("run target %+v: verdict=%q answer=%q diagnostics=%+v, want the committed principal answer", control.Target, outcome.Verdict, answer, outcome.Diagnostics)
	}
	sources := 0
	for index, testCase := range cases {
		if testCase.Provider != upgradetarget.OpenCode || testCase.Mode != control.Mode {
			continue
		}
		sources++
		if outcome, _ = sealOpenCodeHistoricalRun(t, fixture, fmt.Sprintf("%032x", index+1), testCase.Source, stream); outcome.Verdict != task.VerdictRejected {
			t.Errorf("run source %+v published the evidence only its target accepts: verdict=%q", testCase.Source, outcome.Verdict)
		}
	}
	if sources != 3 {
		t.Fatalf("%d eligible run sources for %s, want v2, v3 and v4", sources, control.Mode)
	}
}

// sealOpenCodeHistoricalRun admits taskID in the fixture's store from a
// historical run record under reference, seals stdout and returns the
// collected outcome with any published answer.
func sealOpenCodeHistoricalRun(t *testing.T, f *outputUpgradeFixture, taskID string, reference predicateref.PredicateRef, stdout string) (*taskoutcome.OutcomeRecord, string) {
	t.Helper()
	store, err := openStore(f.root, f.deps.storeDependencies(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer closeOpenCodeStore(t, store)
	brief := []byte("historical brief")
	request, err := admissionrequest.BuildRequest(store.RootID, taskID, upgradetarget.OpenCode, f.workspace, f.testCase.RequestedConfig(), brief, nil)
	if err != nil {
		t.Fatal(err)
	}
	meta := tasktaskmeta.NewMeta(request, recordedrun.Profile(t, f.deps.Catalog, request, f.testCase.Revision, reference, f.deps.Environment), f.supervisor.Binding(), f.runner, metarecord.RunnerOwnershipManaged, upgradetarget.Build)
	td, err := store.CreateTask(taskID, &request, brief, &meta)
	if err != nil {
		t.Fatal(err)
	}
	defer closeOpenCodeTask(t, td)
	outcome := fixtureturn.WithSession(t, td, upgradetarget.OpenCode, f.session, reference, stdout)
	if outcome.Verdict != task.VerdictCommitted {
		return outcome, ""
	}
	answer, err := os.ReadFile(filepath.Join(td.Dir, outcome.Payload.Basename))
	if err != nil {
		t.Fatal(err)
	}
	return outcome, string(answer)
}
