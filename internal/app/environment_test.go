package app

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/candidatehistory"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/continuationargs"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/launchselectors"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/missingsession"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/preparedbytes"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordedcase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordedrunner"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/recordedturn"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/scratchdir"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/selectorproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/supervisorconfig"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	pueueenv "github.com/hishamkaram/delegation-layer/internal/pueue/controlenv"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

type recordedEnvironmentFixture struct {
	component  *componentfixture.Owner
	testCase   recordedcase.Case
	root       string
	workspace  string
	runner     string
	cliDir     string
	supervisor *pueue.Client
	// commandLog and statusPath belong to the external supervisor fixture;
	// submissions records the private pair's stashed adds.
	commandLog, statusPath, submissions string
	saved, caller                       launchselectors.Scope
	// ambient is a third scope that reconstructs both admitted tasks later.
	ambient       launchselectors.Scope
	history       candidatehistory.Log
	deps          Dependencies
	predecessorID string
	// session is the exact session the sealed predecessor reports.
	session     string
	predecessor map[string][]byte
}

// recordedSupervisorKind selects the supervisor binding the predecessor is
// admitted under: an explicit external configuration or the state root's
// private pair.
type recordedSupervisorKind uint8

const (
	recordedExternalSupervisor recordedSupervisorKind = iota
	recordedPrivateSupervisor
)

// recordedFixtureOptions are the few choices a recorded-environment fixture
// may vary; the zero value is an external supervisor and a provider CLI that
// only exits 0.
type recordedFixtureOptions struct {
	supervisor recordedSupervisorKind
	// providerScript, when set, is the caller-visible provider CLI.
	providerScript string
	// installedRunner selects, for the successor only, this test binary
	// installed as the state root's protected managed runner.
	installedRunner bool
}

func newRecordedEnvironmentFixture(t *testing.T, testCase recordedcase.Case) *recordedEnvironmentFixture {
	t.Helper()
	return newRecordedEnvironmentFixtureWith(t, testCase, recordedFixtureOptions{})
}

func newRecordedEnvironmentFixtureWith(t *testing.T, testCase recordedcase.Case, options recordedFixtureOptions) *recordedEnvironmentFixture {
	t.Helper()
	// The provider writable roots include /tmp, and static admission rejects a
	// state root inside them, so the whole fixture lives under the user's home.
	userHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	base, err := filepath.EvalSymlinks(scratchdir.New(t, userHome, ".delegate-recorded-environment-"))
	if err != nil {
		t.Fatal(err)
	}
	fixture := &recordedEnvironmentFixture{
		testCase: testCase, root: filepath.Join(base, "state"), workspace: filepath.Join(base, "workspace"),
		runner: filepath.Join(base, "delegate-run"), cliDir: filepath.Join(base, "cli"),
		saved: launchselectors.New(t, base, "saved"), caller: launchselectors.New(t, base, "caller"), ambient: launchselectors.New(t, base, "ambient"),
		predecessorID: strings.Repeat("a", 32),
	}
	if options.supervisor == recordedPrivateSupervisor {
		fixture.component = componentfixture.NewIn(t, componentfixture.Finite, base)
		fixture.root = fixture.component.Root()
	}
	for _, dir := range []string{fixture.workspace, fixture.cliDir} {
		if err = os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	execfixture.WriteExecutable(t, fixture.runner, "#!/bin/sh\nexit 0\n")
	providerScript := options.providerScript
	if providerScript == "" {
		providerScript = "#!/bin/sh\nexit 0\n"
	}
	execfixture.WriteExecutable(t, filepath.Join(fixture.cliDir, testCase.Binary), providerScript)
	supervisorOptions, clientPath := fixture.bindSupervisor(t, options.supervisor)
	t.Cleanup(func() {
		if err := fixture.supervisor.Close(); err != nil {
			t.Error(err)
		}
	})
	supervisorOptions.ControlOwnerExecutable = applaunch.Executable(t)
	fixture.deps = Dependencies{
		ResourceChecker: resourcecheck.Clear(),
		Catalog:         fixture.history.Catalog(t, testCase), SupervisorOptions: supervisorOptions, RunnerExecutable: fixture.runner,
		InitialSupervisorExecutable: clientPath,
	}
	if fixture.component != nil {
		fixture.deps = withSupervisorProbeRouting(t, fixture.deps, fixture.component)
	}
	fixture.saved.Apply(t, fixture.cliDir)
	fixture.admitSealedPredecessor(t)
	if options.installedRunner {
		fixture.installRunner(t)
	}
	fixture.caller.Apply(t, fixture.cliDir)
	return fixture
}

// bindSupervisor binds the fixture's supervisor of kind and returns its
// command options and client executable. The private pair needs the state
// root's identity, so that kind creates the store first.
func (f *recordedEnvironmentFixture) bindSupervisor(t *testing.T, kind recordedSupervisorKind) (pueue.Options, string) {
	t.Helper()
	if kind == recordedExternalSupervisor {
		var options pueue.Options
		f.supervisor, options, f.statusPath, f.commandLog = newOrdinarySubmissionReceiptSupervisor(t)
		return options, f.supervisor.Binding().ClientExecutable
	}
	store, err := taskdir.InitStoreWithPredicates(f.root, f.testCase.Catalog(t).Registry())
	if err != nil {
		t.Fatal(err)
	}
	rootID := store.RootID
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	supervisor, options, clientPath, _ := bindRefusedContinuePair(t, f.component, rootID)
	f.supervisor, f.submissions = supervisor, filepath.Join(filepath.Dir(supervisor.Binding().ConfigPath), "submissions")
	return options, clientPath
}

func (f *recordedEnvironmentFixture) admitSealedPredecessor(t *testing.T) {
	t.Helper()
	store, err := openStore(f.root, f.deps.storeDependencies(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	seed := recordedturn.Seed{
		Case: f.testCase, PredecessorID: f.predecessorID, Workspace: f.workspace,
		Runner: f.runner, Supervisor: f.supervisor, Catalog: f.deps.Catalog,
	}
	f.session, f.predecessor = seed.Create(t, store)
}

func (f *recordedEnvironmentFixture) command() continuationargs.Input {
	return continuationargs.Input{Root: f.root, Workspace: f.workspace, PredecessorID: f.predecessorID, Case: f.testCase}
}

// TestContinuationAdmitsSuccessorInCallerLaunchEnvironment proves that both
// public commands admit the new successor in the caller's captured scope: the
// predecessor's record decides compatibility only. Static validation and
// creation compile the same candidate, an explicit --pueue-config keeps
// precedence over the caller scope's DELEGATE_PUEUE_CONFIG, and each admitted
// record later reconstructs from its own saved scope under a third ambient one.
func TestContinuationAdmitsSuccessorInCallerLaunchEnvironment(t *testing.T) {
	for _, testCase := range recordedcase.All() {
		for _, entryPoint := range []string{"continue --task", "dispatch --resume-task"} {
			t.Run(testCase.Name+"/"+entryPoint, func(t *testing.T) {
				fixture := newRecordedEnvironmentFixture(t, testCase)
				code, response := fixture.run(t, entryPoint, fixture.supervisor.Binding().ConfigPath)
				if code != 0 || response.TaskRecord != "created" || response.TaskID == "" {
					t.Fatalf("%s exit=%d response=%+v", entryPoint, code, response)
				}
				// The command's own admission is what the hook assertion judges; the
				// worker rebuild inside assertSuccessor adds later captures.
				admitted := fixture.history.Admission()
				successor := preparedbytes.Read(t, fixture.taskDir(response.TaskID))
				fixture.assertSuccessor(t, response.TaskID)
				admitted.RequireHook(t, response.TaskID)
				fixture.assertReconstructedCandidates(t, response.TaskID)
				fixture.caller.RequireRestored(t, fixture.cliDir)
				fixture.assertAmbientReconstruction(t, response.TaskID)
				fixture.assertPredecessorUnchanged(t)
				if got := preparedbytes.Read(t, fixture.taskDir(response.TaskID)); !maps.EqualFunc(got, successor, bytes.Equal) {
					t.Fatal("successor records changed after admission")
				}
				assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 1)
			})
		}
	}
}

// run executes entryPoint through the public command and decodes its JSON
// response, using configPath as in continuationargs.Input.Arguments.
func (f *recordedEnvironmentFixture) run(t *testing.T, entryPoint, configPath string) (int, controlresponse.Envelope) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(f.command().Arguments(t, entryPoint, configPath), &stdout, &stderr, f.deps)
	var response controlresponse.Envelope
	if err := json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("%s exit=%d stdout=%q stderr=%q: %v", entryPoint, code, stdout.String(), stderr.String(), err)
	}
	return code, response
}

func (f *recordedEnvironmentFixture) taskDir(id string) string {
	return filepath.Join(f.root, "tasks", id)
}

func (f *recordedEnvironmentFixture) loadRecords(t *testing.T, id string) (request *taskspec.TaskRecord, meta *metarecord.MetaRecord) {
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
	request, meta, err = td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	return request, meta
}

func (f *recordedEnvironmentFixture) assertSuccessor(t *testing.T, id string) {
	t.Helper()
	predecessorRequest, predecessorMeta := f.loadRecords(t, f.predecessorID)
	request, meta := f.loadRecords(t, id)
	if request.PriorSession == nil || request.PriorSession.ConversationID != f.session || request.PriorSession.PredecessorTaskID != f.predecessorID {
		t.Fatalf("successor lost the exact session identity: %+v", request.PriorSession)
	}
	if !meta.EnvironmentRecorded || slices.Equal(meta.Environment, predecessorMeta.Environment) {
		t.Fatalf("successor environment %s recorded=%t copied the predecessor's %s", selectorproof.Count(meta.Environment), meta.EnvironmentRecorded, selectorproof.Count(predecessorMeta.Environment))
	}
	selectorproof.RequireAbsent(t, "successor metadata environment", meta.Environment, f.saved.Paths())
	selectorproof.Require(t, "successor metadata environment", meta.Environment, f.caller.Home())
	if meta.EffectiveConfig.Policy == nil || predecessorMeta.EffectiveConfig.Policy == nil {
		t.Fatalf("admitted policy missing (successor=%t predecessor=%t)", meta.EffectiveConfig.Policy != nil, predecessorMeta.EffectiveConfig.Policy != nil)
	}
	selectorproof.RequireAbsent(t, "successor writable roots", meta.EffectiveConfig.Policy.WritableRoots, f.saved.Paths())
	if request.Mode != predecessorRequest.Mode {
		t.Fatalf("successor mode=%q differs from predecessor mode=%q", request.Mode, predecessorRequest.Mode)
	}
	if version := f.testCase.PredicateVersion; version != "" && (predecessorMeta.Predicate.Version != version || !meta.Predicate.Equal(predecessorMeta.Predicate)) {
		t.Fatalf("successor predicate %+v and predecessor predicate %+v, want both %s", meta.Predicate, predecessorMeta.Predicate, version)
	}
	f.assertWorkerRebuild(t, request, meta)
}

// assertWorkerRebuild repeats the managed worker's own reconstruction: it
// selects the saved launch scope and must match the persisted successor
// without changing the process environment.
func (f *recordedEnvironmentFixture) assertWorkerRebuild(t *testing.T, request *taskspec.TaskRecord, meta *metarecord.MetaRecord) {
	t.Helper()
	ambient := os.Environ()
	scoped, err := scopedDependencies(f.deps.withCapturedEnvironment(), meta.Environment, meta.EnvironmentRecorded)
	if err != nil {
		t.Fatal(err)
	}
	_, matchErr := prepareMatchedProfile(scoped, f.root, *request, *meta)
	if !slices.Equal(os.Environ(), ambient) {
		t.Fatal("worker reconstruction changed the process environment")
	}
	if matchErr != nil {
		t.Fatalf("worker reconstruction no longer matches the persisted successor: %v", matchErr)
	}
}

func (f *recordedEnvironmentFixture) assertReconstructedCandidates(t *testing.T, successorID string) {
	t.Helper()
	records := map[string]*metarecord.MetaRecord{}
	_, records[f.predecessorID] = f.loadRecords(t, f.predecessorID)
	_, records[successorID] = f.loadRecords(t, successorID)
	f.history.RequireReconstructed(t, records)
}

// assertAmbientReconstruction moves the process to a third scope and rebuilds
// both admitted tasks: each record owns its launch scope, so neither adopts
// the ambient values.
func (f *recordedEnvironmentFixture) assertAmbientReconstruction(t *testing.T, successorID string) {
	t.Helper()
	f.ambient.Apply(t, f.cliDir)
	for _, id := range []string{f.predecessorID, successorID} {
		request, meta := f.loadRecords(t, id)
		selectorproof.RequireAbsent(t, "admitted environment", meta.Environment, f.ambient.Paths())
		f.assertWorkerRebuild(t, request, meta)
	}
}

func (f *recordedEnvironmentFixture) assertPredecessorUnchanged(t *testing.T) {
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
	td, err := store.OpenTask(f.predecessorID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	preparedbytes.RequireUnchanged(t, td.Dir, f.predecessor)
}

// installRunner selects the built test installation in place for successors;
// predecessor records remain unchanged.
func (f *recordedEnvironmentFixture) installRunner(t *testing.T) {
	t.Helper()
	f.deps.RunnerExecutable = applaunch.Executable(t)
}

// inspectTask returns one task's current evidence inspection.
func (f *recordedEnvironmentFixture) inspectTask(t *testing.T, id string) *taskfacts.TaskInspection {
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
	inspection, err := td.Inspect()
	if err != nil {
		t.Fatal(err)
	}
	return inspection
}

// TestRecordedEnvironmentRunnerHelper is the re-executed runner. It runs only
// with a recordedrunner.Request, rebuilds the fixture's catalog and supervisor
// dependencies, and invokes the production runner entry for one task with a
// counting Start hook.
func TestRecordedEnvironmentRunnerHelper(t *testing.T) {
	request := recordedrunner.Read(t)
	testCase, found := recordedcase.Named(request.Case)
	if !found {
		t.Fatalf("unknown recorded-environment case %q", request.Case)
	}
	var launches launchCounter
	deps := Dependencies{
		ResourceChecker: resourcecheck.Clear(),
		Catalog:         testCase.Catalog(t),
		SupervisorOptions: pueue.Options{
			Environment:        append(pueueenv.Default(), "FAKE_COMMAND_LOG="+request.CommandLog, "FAKE_STATUS_PATH="+request.StatusPath),
			ObservationTimeout: pueue.DefaultObservationTimeout,
		},
		RunnerExecutable: request.Runner, InitialSupervisorExecutable: request.SupervisorClient,
		ExecutionHooks: launches.hooks(),
	}
	run := runRunner(runnerargs.Values{Root: request.Root, TaskID: request.TaskID}, deps)
	result := recordedrunner.Result{Code: run.code, Starts: launches.starts, Publication: run.response.Publication}
	if run.err != nil {
		result.Err = run.err.Error()
	}
	if run.response.Outcome != nil {
		result.Verdict = run.response.Outcome.Verdict
	}
	request.Write(t, result)
}

// TestContinuationMissingNativeSessionFailsClosedAtLaunch runs, for every
// production continuation registration and both public commands, a successor
// whose valid recorded predecessor session the provider can no longer load.
// The public command admits the successor in the caller's scope; the runner's
// own profile preparation and launch boundary then start the provider exactly
// once. The provider's refusal seals a rejected outcome with no answer: no
// fresh session, route fallback, retry, or second submission follows, and a
// runner replay under a third scope launches nothing.
func TestContinuationMissingNativeSessionFailsClosedAtLaunch(t *testing.T) {
	for _, testCase := range recordedcase.All() {
		for _, entryPoint := range []string{"continue --task", "dispatch --resume-task"} {
			t.Run(testCase.Name+"/"+entryPoint, func(t *testing.T) {
				runMissingSessionScenario(t, testCase, entryPoint)
			})
		}
	}
}

func runMissingSessionScenario(t *testing.T, testCase recordedcase.Case, entryPoint string) {
	t.Helper()
	fixture := newRecordedEnvironmentFixtureWith(t, testCase, recordedFixtureOptions{
		providerScript:  missingsession.Script(testCase.Provider),
		installedRunner: true,
	})
	code, response := fixture.run(t, entryPoint, fixture.supervisor.Binding().ConfigPath)
	if code != 0 || response.TaskRecord != "created" || response.TaskID == "" {
		t.Fatalf("%s exit=%d record=%s failure=%+v", entryPoint, code, response.TaskRecord, response.Failure)
	}
	successor := preparedbytes.Read(t, fixture.taskDir(response.TaskID))
	request, meta := fixture.loadRecords(t, response.TaskID)
	worker := recordedrunner.Request{
		Case: fixture.testCase.Name, Root: fixture.root, TaskID: response.TaskID, Runner: fixture.deps.RunnerExecutable,
		SupervisorClient: fixture.deps.InitialSupervisorExecutable, CommandLog: fixture.commandLog, StatusPath: fixture.statusPath,
	}
	result := worker.Run(t, request.RootID, meta)
	missingsession.RequireRejected(t, testCase.Provider, result)
	missingsession.RequireTranscript(t, fixture.cliDir, fixture.testCase, fixture.session)
	fixture.assertReplayLaunchesNothing(t, response.TaskID)
	fixture.assertPredecessorUnchanged(t)
	if got := preparedbytes.Read(t, fixture.taskDir(response.TaskID)); !maps.EqualFunc(got, successor, bytes.Equal) {
		t.Fatal("successor records changed after its rejected launch")
	}
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 1)
}

// assertReplayLaunchesNothing replays the runner for the sealed successor
// under the third, ambient scope. The terminal task returns without starting
// the provider again; the reaped runner left one started, sealed, rejected turn.
func (f *recordedEnvironmentFixture) assertReplayLaunchesNothing(t *testing.T, id string) {
	t.Helper()
	f.ambient.Apply(t, f.cliDir)
	var launches launchCounter
	deps := f.deps
	deps.ExecutionHooks = launches.hooks()
	replay := runRunner(runnerargs.Values{Root: f.root, TaskID: id}, deps)
	if replay.err != nil || replay.code != 0 || launches.starts != 0 {
		t.Fatalf("runner replay under a third scope: code=%d err=%v starts=%d", replay.code, replay.err, launches.starts)
	}
	inspection := f.inspectTask(t, id)
	if !inspection.StartedExists || !inspection.SealExists || !inspection.OutcomeExists || inspection.Publication != task.PublicationRejected {
		t.Fatalf("successor evidence after replay: %+v", inspection)
	}
	missingsession.RequireTranscript(t, f.cliDir, f.testCase, f.session)
}

// TestPrivateContinuationKeepsPredecessorBindingOverCallerSupervisorConfig
// runs both public commands for a predecessor bound to the state root's
// private supervisor while the caller's scope names another configuration in
// DELEGATE_PUEUE_CONFIG. That scope value cannot retarget the private binding:
// the successor is admitted on the predecessor's own private generation and
// the process environment is unchanged. The paired explicit --pueue-config
// keeps its unchanged authority: continue refuses it for a private
// predecessor, and dispatch --resume-task binds the named configuration.
func TestPrivateContinuationKeepsPredecessorBindingOverCallerSupervisorConfig(t *testing.T) {
	testCase := recordedcase.All()[0]
	for _, entryPoint := range []string{"continue --task", "dispatch --resume-task"} {
		t.Run(entryPoint+"/caller scope config", func(t *testing.T) {
			requireCallerScopeKeepsPrivateBinding(t, testCase, entryPoint)
		})
		t.Run(entryPoint+"/explicit external config", func(t *testing.T) {
			requireExplicitConfigAuthority(t, testCase, entryPoint)
		})
	}
}

// requireCallerScopeKeepsPrivateBinding admits the successor without
// --pueue-config while the caller scope's DELEGATE_PUEUE_CONFIG names an
// external configuration.
func requireCallerScopeKeepsPrivateBinding(t *testing.T, testCase recordedcase.Case, entryPoint string) {
	t.Helper()
	fixture := newRecordedEnvironmentFixtureWith(t, testCase, recordedFixtureOptions{supervisor: recordedPrivateSupervisor})
	callerConfig := os.Getenv("DELEGATE_PUEUE_CONFIG")
	if callerConfig == "" || supervisorroot.IsPrivateConfig(fixture.root, callerConfig) {
		t.Fatal("caller scope does not name an external supervisor configuration")
	}
	code, response := fixture.run(t, entryPoint, "")
	if code != 0 || response.TaskRecord != "created" || response.TaskID == "" {
		t.Fatalf("%s exit=%d record=%s failure=%+v", entryPoint, code, response.TaskRecord, response.Failure)
	}
	_, predecessorMeta := fixture.loadRecords(t, fixture.predecessorID)
	_, successorMeta := fixture.loadRecords(t, response.TaskID)
	if successorMeta.SupervisorConfig != predecessorMeta.SupervisorConfig || !supervisorroot.IsPrivateConfig(fixture.root, successorMeta.SupervisorConfig.ConfigPath) {
		t.Fatal("successor left the predecessor's private supervisor binding")
	}
	if got := os.Getenv("DELEGATE_PUEUE_CONFIG"); got != callerConfig {
		t.Fatal("continuation changed the process supervisor configuration")
	}
	supervisorconfig.RequirePrivate(t, fixture.submissions, "add\n")
	fixture.assertPredecessorUnchanged(t)
}

// requireExplicitConfigAuthority passes a live external configuration as an
// explicit --pueue-config. continue keeps the canonical refusal of any
// explicit configuration for a private predecessor; dispatch --resume-task
// keeps the caller's explicit authority and binds the named configuration.
func requireExplicitConfigAuthority(t *testing.T, testCase recordedcase.Case, entryPoint string) {
	t.Helper()
	// The explicit configuration is allocated before the fixture installs the
	// simulated caller scope, so its temporary directory comes from the real
	// native TMPDIR and the simulated scope does not lengthen its supervisor
	// endpoint.
	explicitConfig := supervisorconfig.WriteExternal(t)
	fixture := newRecordedEnvironmentFixtureWith(t, testCase, recordedFixtureOptions{supervisor: recordedPrivateSupervisor})
	fixture.caller.RequireOutsideTemp(t, explicitConfig)
	code, response := fixture.run(t, entryPoint, explicitConfig)
	supervisorconfig.RequirePrivate(t, fixture.submissions, "")
	fixture.assertPredecessorUnchanged(t)
	explicitSubmissions := supervisorconfig.ReadSubmissions(t, filepath.Join(filepath.Dir(explicitConfig), "submissions"))
	if entryPoint == "continue --task" {
		if code == 0 || response.TaskRecord != "not_created" || response.Failure == nil ||
			response.Failure.Code != "task_request_conflict" || response.Failure.Stage != "validate-continuation" {
			t.Fatalf("continue accepted an explicit override of a private predecessor: exit=%d record=%s failure=%+v", code, response.TaskRecord, response.Failure)
		}
		if explicitSubmissions != "" {
			t.Fatalf("refused continuation submitted to the explicit supervisor: %q", explicitSubmissions)
		}
		return
	}
	if code != 0 || response.TaskRecord != "created" || response.TaskID == "" {
		t.Fatalf("dispatch exit=%d record=%s failure=%+v", code, response.TaskRecord, response.Failure)
	}
	if _, successorMeta := fixture.loadRecords(t, response.TaskID); successorMeta.SupervisorConfig.ConfigPath != explicitConfig {
		t.Fatal("dispatch replaced the explicit supervisor configuration")
	}
	if explicitSubmissions != "add\n" {
		t.Fatalf("explicit supervisor submissions = %q, want one add", explicitSubmissions)
	}
}
