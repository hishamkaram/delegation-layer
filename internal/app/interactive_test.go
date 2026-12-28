package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/pistream"
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/pi"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	tasktaskmeta "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
	"github.com/hishamkaram/delegation-layer/internal/testutil/socketfixture"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec/envsnapshot"
)

// TestAdmittedContinuationsReconstructFromExistingRecord proves that an
// already admitted continuation, interactive or headless, reconstructs from
// the catalog's recorded contract and never prepares a fresh current profile.
func TestAdmittedContinuationsReconstructFromExistingRecord(t *testing.T) {
	workspace := supervisorfixturepaths.CanonicalTempDir(t)
	root := supervisorfixturepaths.CanonicalTempDir(t)
	interpreter, err := predicate.Default().Resolve(predicateref.FixturePredicateRef())
	if err != nil {
		t.Fatal(err)
	}
	var freshCalls, existingCalls int
	candidate := func(request taskspec.TaskRecord) providercandidate.ProfileCandidate {
		return providercandidate.ProfileCandidate{
			Directory: request.CanonicalCwd,
			Finalize: func(json.RawMessage, time.Time) (providerprofile.PreparedProfile, error) {
				return providerprofile.PreparedProfile{Plan: execution.Plan{Directory: request.CanonicalCwd}}, nil
			},
		}
	}
	catalog, err := commonprovider.NewCatalog(commonprovider.Registration{
		Description: providercontract.Description{
			ID:               config.ProviderFixture,
			SupportedModes:   []string{config.ModeReadOnly},
			SupportedOptions: []string{providercontract.OptionContinuation, providercontract.OptionInteractive},
			Continuation:     providercontract.ContinuationNative,
			Interaction:      taskinteraction.InteractionCapabilities{SupportedModes: []string{config.ModeReadOnly}, Clarification: true},
			ReadOnly:         providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
			Runtime:          providercontract.RuntimeCapability{RequiredFlags: []string{"--fixture"}},
			Discoverable:     true,
		},
		Prepare: func(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
			freshCalls++
			return candidate(request), nil
		},
		PrepareExisting: func(request taskspec.TaskRecord, _ metarecord.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
			existingCalls++
			return candidate(request), nil
		},
		Interpreters: []predicate.Interpreter{interpreter},
	})
	if err != nil {
		t.Fatal(err)
	}
	deps := continuationDependencies(Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), Catalog: catalog}, metarecord.MetaRecord{})
	base := taskspec.TaskRecord{
		Provider: config.ProviderFixture, Mode: config.ModeReadOnly, CanonicalCwd: workspace,
		TaskID: "0123456789abcdef0123456789abcdef", RootID: "fedcba9876543210fedcba9876543210",
		BriefLength: 1, BudgetNanos: int64(time.Minute),
		RequestedConfig: taskrequest.TaskConfig{Permission: config.ModeReadOnly},
		PriorSession:    &taskspec.PriorSession{Provider: config.ProviderFixture, ConversationID: "session", PredecessorTaskID: "abcdef0123456789abcdef0123456789"},
	}

	interactive := base
	interactive.RequestedConfig.Interactive = true
	if _, _, err := admissionProfiles(deps).ExistingContext(context.Background(), root, interactive, metarecord.MetaRecord{}); err != nil {
		t.Fatal(err)
	}
	if freshCalls != 0 || existingCalls != 1 {
		t.Fatalf("admitted interactive continuation candidate calls: fresh=%d existing=%d", freshCalls, existingCalls)
	}

	if _, _, err := admissionProfiles(deps).ExistingContext(context.Background(), root, base, metarecord.MetaRecord{}); err != nil {
		t.Fatal(err)
	}
	if freshCalls != 0 || existingCalls != 2 {
		t.Fatalf("admitted headless continuation candidate calls: fresh=%d existing=%d", freshCalls, existingCalls)
	}
}

// TestInteractiveDispatchResumeUsesCallerPiSessionRoot proves that an
// interactive successor is a new task in the caller's captured scope, like an
// ordinary one: the predecessor's saved Pi session root is eligibility
// evidence only and never selects the successor's environment.
func TestInteractiveDispatchResumeUsesCallerPiSessionRoot(t *testing.T) {
	prepareFailure := errors.New("actual candidate preparation failed")
	for _, continueCommand := range []bool{false, true} {
		for _, testCase := range []interactivePiResumeTestCase{
			{name: "successful admission"},
			{name: "candidate preparation error", failAdmission: true},
			{name: "missing predecessor environment", missingEnvironment: true},
		} {
			testCase.continueCommand = continueCommand
			name := "dispatch --resume-task/" + testCase.name
			if continueCommand {
				name = "continue --task/" + testCase.name
			}
			t.Run(name, func(t *testing.T) {
				fixture := newInteractivePiResumeFixture(t, testCase, prepareFailure)
				result := dispatchInteractivePiResume(fixture)

				assertInteractivePiResumeResult(t, fixture, result)
			})
		}
	}
}

type interactivePiResumeTestCase struct {
	name               string
	failAdmission      bool
	missingEnvironment bool
	continueCommand    bool
}

type interactivePiResumeFixture struct {
	testCase              interactivePiResumeTestCase
	prepareFailure        error
	callerHome            string
	callerSessionRoot     string
	savedSessionRoot      string
	savedEnvironment      []string
	root                  string
	workspace             string
	runner                string
	supervisor            *pueue.Client
	options               pueue.Options
	commandLog            string
	deps                  Dependencies
	candidateSessionRoots []string
	predecessorID         string
	sessionID             string
}

func newInteractivePiResumeFixture(t *testing.T, testCase interactivePiResumeTestCase, prepareFailure error) *interactivePiResumeFixture {
	t.Helper()
	fixture := &interactivePiResumeFixture{
		testCase:       testCase,
		prepareFailure: prepareFailure,
		root:           filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "state"),
		workspace:      supervisorfixturepaths.CanonicalTempDir(t),
		runner:         filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run"),
		predecessorID:  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		sessionID:      "11111111-1111-4111-8111-111111111111",
	}
	configureInteractivePiResumeEnvironment(t, fixture)
	execfixture.WriteExecutable(t, fixture.runner, "#!/bin/sh\nexit 0\n")
	fixture.supervisor, fixture.options, _, fixture.commandLog = newOrdinarySubmissionReceiptSupervisor(t)
	t.Cleanup(func() {
		if err := fixture.supervisor.Close(); err != nil {
			t.Error(err)
		}
	})
	fixture.deps = newInteractivePiResumeDependencies(t, fixture)
	prepareInteractivePiResumePredecessor(t, fixture)
	return fixture
}

func configureInteractivePiResumeEnvironment(t *testing.T, fixture *interactivePiResumeFixture) {
	t.Helper()
	savedHome := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "saved-home")
	// Keep this HOME short: on Linux, the supervisor fixture acquires its socket
	// root below it.
	fixture.callerHome = filepath.Join(socketfixture.TempRoot(t), "caller-home")
	fixture.callerSessionRoot = filepath.Join(fixture.callerHome, "pi-sessions")
	fixture.savedSessionRoot = filepath.Join(savedHome, "pi-sessions")
	for _, path := range []string{fixture.callerSessionRoot, fixture.savedSessionRoot} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	pathValue := os.Getenv("PATH")
	t.Setenv("HOME", fixture.callerHome)
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", fixture.callerSessionRoot)
	fixture.savedEnvironment = []string{
		"HOME=" + savedHome,
		"PATH=" + pathValue,
		"PI_CODING_AGENT_SESSION_DIR=" + fixture.savedSessionRoot,
	}
}

func newInteractivePiResumeDependencies(t *testing.T, fixture *interactivePiResumeFixture) Dependencies {
	t.Helper()
	registration := pi.Registration()
	registration.Description.SupportedOptions = append(registration.Description.SupportedOptions, providercontract.OptionInteractive)
	registration.Description.Interaction = taskinteraction.InteractionCapabilities{
		SupportedModes: []string{config.ModeReadOnly},
		Clarification:  true,
	}
	catalog, err := commonprovider.NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	return Dependencies{
		ResourceChecker: resourcecheck.Clear(),
		Catalog:         catalog,
		PrepareCandidate: func(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
			sessionRoot := envsnapshot.Value(environment, "PI_CODING_AGENT_SESSION_DIR")
			fixture.candidateSessionRoots = append(fixture.candidateSessionRoots, sessionRoot)
			if fixture.testCase.failAdmission && len(fixture.candidateSessionRoots) == 2 {
				return providercandidate.ProfileCandidate{}, fixture.prepareFailure
			}
			profile := fixtureturn.ExecutionProfile(&request, "/usr/bin/true", nil)
			profile.Plan.Predicate = picontract.Reference()
			profile.Plan.Environment = []string{
				"HOME=" + envsnapshot.Value(environment, "HOME"),
				"PATH=" + envsnapshot.Value(environment, "PATH"),
				"PI_CODING_AGENT_SESSION_DIR=" + sessionRoot,
			}
			profile.Interaction = func(tasksession.SessionExpectation, func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error) {
				return nil, nil
			}
			return providercandidate.ReadyCandidate(func(taskspec.TaskRecord) (PreparedProfile, error) { return profile, nil })(request, environment)
		},
		SupervisorOptions:           fixture.options,
		InitialSupervisorExecutable: fixture.supervisor.Binding().ClientExecutable,
	}
}

func prepareInteractivePiResumePredecessor(t *testing.T, fixture *interactivePiResumeFixture) {
	t.Helper()
	store, err := openStore(fixture.root, fixture.deps.storeDependencies(), true)
	if err != nil {
		t.Fatal(err)
	}
	var predecessorDir *taskdir.TaskDir
	t.Cleanup(func() {
		if predecessorDir != nil {
			if closeErr := predecessorDir.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}
		if store != nil {
			if closeErr := store.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}
	})
	brief := []byte("continue this exact Pi session")
	request, err := admissionrequest.BuildRequest(store.RootID, fixture.predecessorID, picontract.Provider, fixture.workspace, taskrequest.TaskConfig{
		Permission: config.ModeReadOnly,
		Budget:     "1m0s",
	}, brief, nil)
	if err != nil {
		t.Fatal(err)
	}
	predecessorProfile := fixtureturn.ExecutionProfile(&request, "/usr/bin/true", nil)
	predecessorProfile.Plan.Predicate = picontract.Reference()
	if !fixture.testCase.missingEnvironment {
		predecessorProfile.Plan.Environment = slices.Clone(fixture.savedEnvironment)
	}
	meta := tasktaskmeta.NewMeta(request, predecessorProfile, fixture.supervisor.Binding(), fixture.runner, metarecord.RunnerOwnershipCustom, "interactive-resume-test")
	predecessorDir, err = store.CreateTask(fixture.predecessorID, &request, brief, &meta)
	if err != nil {
		t.Fatal(err)
	}
	sealInteractivePiPredecessor(t, predecessorDir, fixture.sessionID, fixture.workspace)
	if err = predecessorDir.Close(); err != nil {
		t.Fatal(err)
	}
	predecessorDir = nil
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store = nil
}

func dispatchInteractivePiResume(fixture *interactivePiResumeFixture) commandResult {
	if fixture.testCase.continueCommand {
		return continueTask(Arguments{Values: commandinput.Values{Root: fixture.root, TaskID: fixture.predecessorID, PueueConfig: fixture.supervisor.Binding().ConfigPath, Runner: fixture.runner, Config: taskrequest.TaskConfig{Interactive: true, Budget: "1m"}}}, fixture.deps)
	}
	return dispatch(Arguments{Values: commandinput.Values{Root: fixture.root, Provider: picontract.Provider, Cwd: fixture.workspace, BriefBytes: []byte("continue the Pi session interactively"), ResumeTask: fixture.predecessorID, PueueConfig: fixture.supervisor.Binding().ConfigPath, Runner: fixture.runner, Config: taskrequest.TaskConfig{
		Permission:  config.ModeReadOnly,
		Budget:      "1m",
		Interactive: true,
	}}}, fixture.deps)
}

func assertInteractivePiResumeResult(t *testing.T, fixture *interactivePiResumeFixture, result commandResult) {
	t.Helper()
	assertInteractivePiResumeCandidateRoots(t, fixture, result)
	assertInteractivePiResumeCallerEnvironment(t, fixture)
	switch {
	case fixture.testCase.missingEnvironment:
		assertInteractivePiMissingEnvironment(t, fixture, result)
	case fixture.testCase.failAdmission:
		assertInteractivePiPreparationFailure(t, fixture, result)
	default:
		assertInteractivePiSuccessfulResume(t, fixture, result)
	}
}

func assertInteractivePiResumeCandidateRoots(t *testing.T, fixture *interactivePiResumeFixture, result commandResult) {
	t.Helper()
	if fixture.testCase.missingEnvironment {
		if len(fixture.candidateSessionRoots) != 0 {
			t.Fatalf("missing predecessor environment prepared candidates with ambient state: %v", fixture.candidateSessionRoots)
		}
		return
	}
	// Dispatch validates and creates; continue also validates before recovery.
	if len(fixture.candidateSessionRoots) < 2 || slices.ContainsFunc(fixture.candidateSessionRoots, func(root string) bool { return root != fixture.callerSessionRoot }) {
		t.Fatalf("Pi candidate session roots = %v, want every validation to use %q; dispatch result=%+v", fixture.candidateSessionRoots, fixture.callerSessionRoot, result)
	}
}

func assertInteractivePiResumeCallerEnvironment(t *testing.T, fixture *interactivePiResumeFixture) {
	t.Helper()
	if got := os.Getenv("HOME"); got != fixture.callerHome {
		t.Errorf("caller HOME after dispatch = %q, want %q", got, fixture.callerHome)
	}
	if got := os.Getenv("PI_CODING_AGENT_SESSION_DIR"); got != fixture.callerSessionRoot {
		t.Errorf("caller Pi session root after dispatch = %q, want %q", got, fixture.callerSessionRoot)
	}
}

func assertInteractivePiMissingEnvironment(t *testing.T, fixture *interactivePiResumeFixture, result commandResult) {
	t.Helper()
	if result.code == 0 || result.err == nil || !strings.Contains(result.err.Error(), "predecessor launch environment is not recorded") {
		t.Fatalf("missing predecessor environment result = %+v, want explicit continuation failure", result)
	}
	if result.response.TaskRecord != "not_created" {
		t.Fatalf("missing predecessor environment created a successor: %+v", result.response)
	}
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 0)
}

func assertInteractivePiPreparationFailure(t *testing.T, fixture *interactivePiResumeFixture, result commandResult) {
	t.Helper()
	if result.code == 0 || !errors.Is(result.err, fixture.prepareFailure) {
		t.Fatalf("candidate failure result = %+v, want preparation error", result)
	}
	if result.response.TaskRecord != "not_created" {
		t.Fatalf("failed candidate preparation created a successor: %+v", result.response)
	}
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 0)
}

func assertInteractivePiSuccessfulResume(t *testing.T, fixture *interactivePiResumeFixture, result commandResult) {
	t.Helper()
	if result.code != 0 || result.err != nil || result.response.Admission != task.AdmissionAdmitted.String() {
		t.Fatalf("interactive Pi resume dispatch failed: %+v", result)
	}
	if result.response.TaskRecord != "created" || result.response.TaskID == "" {
		t.Fatalf("interactive Pi resume did not create a successor task: %+v", result.response)
	}
	assertOrdinarySubmissionCommandCount(t, fixture.commandLog, "add", 1)
	assertInteractivePiSuccessor(t, fixture.root, fixture.deps, result.response.TaskID, fixture.sessionID, fixture.callerSessionRoot)
}

func sealInteractivePiPredecessor(t *testing.T, td *taskdir.TaskDir, sessionID, workspace string) {
	t.Helper()
	start, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	if err = start.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordProviderIdentity(tasksession.SessionIdentity{Provider: picontract.Provider, ConversationID: sessionID}); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordStarted(0); err != nil {
		t.Fatal(err)
	}
	if err = td.WriteRawFiles(string(pistream.Success(sessionID, workspace)), ""); err != nil {
		t.Fatal(err)
	}
	if _, err = td.Seal(exitrecord.InvocationStarted, 0, "", picontract.Reference()); err != nil {
		t.Fatal(err)
	}
	if err = start.Release(); err != nil {
		t.Fatal(err)
	}
	outcome, cleanupErr, collectErr := td.Collect(picontract.Reference())
	if cleanupErr != nil || collectErr != nil || outcome == nil {
		t.Fatalf("sealing Pi predecessor cleanup=%v collect=%v outcome=%+v", cleanupErr, collectErr, outcome)
	}
}

func assertInteractivePiSuccessor(t *testing.T, root string, deps Dependencies, id, sessionID, sessionRoot string) {
	t.Helper()
	store, err := openStore(root, deps.storeDependencies(), false)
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
	if err != nil {
		t.Fatal(err)
	}
	if request == nil || meta == nil || request.PriorSession == nil || request.PriorSession.ConversationID != sessionID {
		t.Fatalf("successor lost the exact Pi session identity: request=%+v", request)
	}
	if !slices.Contains(meta.Environment, "PI_CODING_AGENT_SESSION_DIR="+sessionRoot) {
		t.Fatalf("successor metadata did not record the caller Pi session root (%d entries)", len(meta.Environment))
	}
	if request.RequestedConfig.Interactive != true {
		t.Fatalf("successor lost interactive mode: %+v", request.RequestedConfig)
	}
}
