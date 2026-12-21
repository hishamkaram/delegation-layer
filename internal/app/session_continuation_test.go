package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/preflightcase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/timeoutproof"

	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskpriorresolution "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/priorresolution"
	taskpriortermination "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/priortermination"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/priorfixture"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/handoff"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskoutcome "github.com/hishamkaram/delegation-layer/internal/task/outcome"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestRunProviderReleasesContinuationOnCommittedAndRejected(t *testing.T) {
	cases := []struct {
		name        string
		executable  string
		arguments   []string
		publication task.Publication
	}{
		{name: "committed", executable: "/usr/bin/printf", arguments: []string{"answer\n"}, publication: task.PublicationCommitted},
		{name: "rejected", executable: "/usr/bin/true", publication: task.PublicationRejected},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, td, req := priorfixture.New(t, false, testPriorSession())
			defer lifecyclefixture.CloseAppTestTask(t, store, td)
			successor, _ := lifecyclefixture.NewAppTaskInStore(t, store, strings.Repeat("d", 32), false, testPriorSession())
			defer func() {
				closeErr := successor.Close()
				if closeErr != nil {
					t.Error(closeErr)
				}
			}()
			if err := td.ClaimSession(req.Provider, req.PriorSession.ConversationID); err != nil {
				t.Fatal(err)
			}
			rewriteAppProviderExecutable(t, td, tc.executable)
			profile := fixtureturn.ExecutionProfile(req, tc.executable, tc.arguments)
			result := runProvider(controlresponse.New("dispatch"), store, td, req, profile, nil, nil, Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), PrepareProfile: func(taskspec.TaskRecord) (PreparedProfile, error) {
				return profile, nil
			}})
			if result.code != 0 || result.err != nil {
				t.Fatalf("terminal provider run failed: %+v", result)
			}
			if result.response.Publication != tc.publication.String() || result.response.Outcome == nil {
				t.Fatalf("terminal winner was not preserved: %+v", result.response)
			}
			if err := successor.ClaimSession(req.Provider, req.PriorSession.ConversationID); err != nil {
				t.Fatalf("successor could not claim released session: %v", err)
			}
		})
	}
}

func TestRunRunnerReleasesAlreadyTerminalAndSealedContinuations(t *testing.T) {
	t.Run("sealed recovery", func(t *testing.T) { assertRunRunnerReleasesContinuation(t, false) })
	t.Run("already terminal", func(t *testing.T) { assertRunRunnerReleasesContinuation(t, true) })
}

func assertRunRunnerReleasesContinuation(t *testing.T, alreadyTerminal bool) {
	t.Helper()
	store, td, req := priorfixture.New(t, true, testPriorSession())
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	successor, _ := lifecyclefixture.NewAppTaskInStore(t, store, strings.Repeat("e", 32), false, testPriorSession())
	defer func() {
		closeErr := successor.Close()
		if closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if err := td.ClaimSession(req.Provider, req.PriorSession.ConversationID); err != nil {
		t.Fatal(err)
	}
	if alreadyTerminal {
		if _, cleanupErr, collectErr := td.Collect(predicateref.FixturePredicateRef()); cleanupErr != nil || collectErr != nil {
			t.Fatalf("preparing terminal winner cleanup=%v collect=%v", cleanupErr, collectErr)
		}
	}
	result := runRunner(runnerargs.Values{Root: store.Root, TaskID: req.TaskID}, Dependencies{ResourceChecker: resourcecheck.Clear()})
	if result.code != 0 || result.err != nil {
		t.Fatalf("recovery run failed: %+v", result)
	}
	if result.response.Outcome == nil || result.response.Publication != task.PublicationCommitted.String() {
		t.Fatalf("recovery lost terminal winner: %+v", result.response)
	}
	if err := successor.ClaimSession(req.Provider, req.PriorSession.ConversationID); err != nil {
		t.Fatalf("successor could not claim recovered session: %v", err)
	}
}

func TestDispatchExistingReleasesAlreadyTerminalContinuation(t *testing.T) {
	store, td, req := priorfixture.New(t, true, testPriorSession())
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	successor, _ := lifecyclefixture.NewAppTaskInStore(t, store, strings.Repeat("5", 32), false, testPriorSession())
	defer func() {
		if closeErr := successor.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if _, cleanupErr, collectErr := td.Collect(predicateref.FixturePredicateRef()); cleanupErr != nil || collectErr != nil {
		t.Fatalf("preparing terminal winner cleanup=%v collect=%v", cleanupErr, collectErr)
	}
	if err := td.ClaimSession(req.Provider, req.PriorSession.ConversationID); err != nil {
		t.Fatal(err)
	}
	prepareTerminalDispatchPredecessor(t, store, td, req)
	deps := fixtureContinuationDependencies(t, nil, "")
	deps.PredicateRegistry = nativecatalog.New().Registry
	result := dispatch(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: req.TaskID, ResumeTask: req.PriorSession.PredecessorTaskID, Provider: req.Provider, Cwd: req.CanonicalCwd, Config: req.RequestedConfig, BriefBytes: []byte("brief"), PueueConfig: "/tmp/app-pueue.yml"}}, deps)
	if result.code != 0 || result.err != nil || result.response.Outcome == nil {
		t.Fatalf("existing terminal dispatch failed: %+v", result)
	}
	if err := successor.ClaimSession(req.Provider, req.PriorSession.ConversationID); err != nil {
		t.Fatalf("successor could not claim dispatched session: %v", err)
	}
}

func prepareTerminalDispatchPredecessor(t *testing.T, store *taskdir.Store, td *taskdir.TaskDir, req *taskspec.TaskRecord) {
	t.Helper()
	_, meta, err := td.PreparedRecords()
	if err != nil {
		t.Fatal(err)
	}
	predecessor := *req
	predecessor.TaskID, predecessor.PriorSession = req.PriorSession.PredecessorTaskID, nil
	predecessorMeta := *meta
	predecessorMeta.TaskID, predecessorMeta.EnvironmentRecorded = predecessor.TaskID, true
	prior, err := store.CreateTask(predecessor.TaskID, &predecessor, []byte("brief"), &predecessorMeta)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := prior.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	permit, err := prior.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := permit.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	if err = permit.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = prior.RecordProviderIdentity(tasksession.SessionIdentity{Provider: req.Provider, ConversationID: req.PriorSession.ConversationID}); err != nil {
		t.Fatal(err)
	}
	if err = prior.RecordStarted(0); err != nil {
		t.Fatal(err)
	}
	if err = prior.WriteRawFiles("answer\n", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = prior.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	if err = permit.Release(); err != nil {
		t.Fatal(err)
	}
	if _, cleanupErr, collectErr := prior.Collect(predicateref.FixturePredicateRef()); cleanupErr != nil || collectErr != nil {
		t.Fatalf("preparing real continuation predecessor cleanup=%v collect=%v", cleanupErr, collectErr)
	}
}

func TestCollectReleasesRecoveredContinuation(t *testing.T) {
	store, td, req := priorfixture.New(t, true, testPriorSession())
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	successor, _ := lifecyclefixture.NewAppTaskInStore(t, store, strings.Repeat("f", 32), false, testPriorSession())
	defer func() {
		closeErr := successor.Close()
		if closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if err := td.ClaimSession(req.Provider, req.PriorSession.ConversationID); err != nil {
		t.Fatal(err)
	}
	result := collect(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: req.TaskID}}, storeDependencies{})
	if result.code != 0 || result.err != nil || result.response.Outcome == nil {
		t.Fatalf("collect recovery failed: %+v", result)
	}
	if err := successor.ClaimSession(req.Provider, req.PriorSession.ConversationID); err != nil {
		t.Fatalf("successor could not claim collected session: %v", err)
	}
}

func TestPredecessorTerminatedReleasesTerminalContinuation(t *testing.T) {
	store, td, req := priorfixture.New(t, true, testPriorSession())
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	successor, _ := lifecyclefixture.NewAppTaskInStore(t, store, strings.Repeat("8", 32), false, testPriorSession())
	defer func() {
		if closeErr := successor.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if _, cleanupErr, collectErr := td.Collect(predicateref.FixturePredicateRef()); cleanupErr != nil || collectErr != nil {
		t.Fatalf("preparing terminal winner cleanup=%v collect=%v", cleanupErr, collectErr)
	}
	if err := td.ClaimSession(req.Provider, req.PriorSession.ConversationID); err != nil {
		t.Fatal(err)
	}
	if err := taskpriortermination.PredecessorTerminated(store.Root, td, req, observationSupervisorOptions(pueue.Options{}, installation.ExecutableLookup{}, nil)); err != nil {
		t.Fatalf("terminal predecessor was not released: %v", err)
	}
	if err := successor.ClaimSession(req.Provider, req.PriorSession.ConversationID); err != nil {
		t.Fatalf("successor could not claim released predecessor session: %v", err)
	}
}

// A terminal predecessor without provider.ref.json continues from its own
// validated requested session, bound to the immediate predecessor.
func TestResolvePredecessorUsesRecordedInputWhenTerminalIdentityIsAbsent(t *testing.T) {
	store, td, req, successor := newTerminalPredecessorWithoutIdentity(t)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	defer closeAppTestSuccessor(t, successor)
	prior, err := resolveTerminalPredecessor(t, store, req)
	want := taskspec.PriorSession{Provider: req.Provider, ConversationID: req.PriorSession.ConversationID, PredecessorTaskID: req.TaskID}
	if err != nil || prior == nil || *prior != want {
		t.Fatalf("recorded-input predecessor = %+v err=%v, want %+v", prior, err, want)
	}
	if err = successor.ClaimSession(req.Provider, req.PriorSession.ConversationID); err != nil {
		t.Fatalf("successor could not claim the released recorded-input session: %v", err)
	}
}

// A present but invalid identity is never replaced by recorded input, and the
// refusal precedes any release of the terminal predecessor's session claim.
func TestResolvePredecessorPreservesTerminalContinuationBeforeInvalidIdentityError(t *testing.T) {
	store, td, req, successor := newTerminalPredecessorWithoutIdentity(t)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	defer closeAppTestSuccessor(t, successor)
	if err := os.WriteFile(filepath.Join(td.Dir, "provider.ref.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if prior, err := resolveTerminalPredecessor(t, store, req); err == nil || prior != nil {
		t.Fatalf("malformed predecessor identity resolved prior=%+v err=%v", prior, err)
	}
	if err := successor.ClaimSession(req.Provider, req.PriorSession.ConversationID); !errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("invalid predecessor identity released the continuation session: %v", err)
	}
}

func newTerminalPredecessorWithoutIdentity(t *testing.T) (*taskdir.Store, *taskdir.TaskDir, *taskspec.TaskRecord, *taskdir.TaskDir) {
	t.Helper()
	store, td, req := priorfixture.New(t, true, testPriorSession())
	successor, _ := lifecyclefixture.NewAppTaskInStore(t, store, strings.Repeat("9", 32), false, testPriorSession())
	if _, cleanupErr, collectErr := td.Collect(predicateref.FixturePredicateRef()); cleanupErr != nil || collectErr != nil {
		t.Fatalf("preparing terminal predecessor cleanup=%v collect=%v", cleanupErr, collectErr)
	}
	if err := td.ClaimSession(req.Provider, req.PriorSession.ConversationID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(td.Dir, "provider.ref.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("terminal predecessor fixture recorded a provider identity: %v", err)
	}
	return store, td, req, successor
}

func resolveTerminalPredecessor(t *testing.T, store *taskdir.Store, req *taskspec.TaskRecord) (*taskspec.PriorSession, error) {
	t.Helper()
	request, err := admissionrequest.BuildRequest(store.RootID, strings.Repeat("8", 32), req.Provider, req.CanonicalCwd, req.RequestedConfig, []byte("continue"), nil)
	if err != nil {
		t.Fatal(err)
	}
	deps := fixtureContinuationDependencies(t, nil, "").normalized()
	return taskpriorresolution.ResolvePredecessor(store, taskpriorresolution.PredecessorOptions{Admission: staticAdmissionOptions(deps.withCapturedEnvironment()), Supervisor: supervisorAdmissionOptions(deps, deps.SupervisorOptions)}, request, req.TaskID)
}

func closeAppTestSuccessor(t *testing.T, successor *taskdir.TaskDir) {
	t.Helper()
	if err := successor.Close(); err != nil {
		t.Error(err)
	}
}

func TestResolvePredecessorReleasesBudgetHandoffBeforePrivateRecovery(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	priorSession, td, req := newPrivateBudgetStoppedPredecessor(t, store)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)

	request, err := admissionrequest.BuildRequest(store.RootID, strings.Repeat("7", 32), req.Provider, req.CanonicalCwd, req.RequestedConfig, []byte("continue"), nil)
	if err != nil {
		t.Fatal(err)
	}
	deps := fixtureContinuationDependencies(t, nil, filepath.Join(t.TempDir(), "missing-pueue")).normalized()
	resolved, err := taskpriorresolution.ResolvePredecessor(store, taskpriorresolution.PredecessorOptions{Admission: staticAdmissionOptions(deps.withCapturedEnvironment()), Supervisor: supervisorAdmissionOptions(deps, deps.SupervisorOptions)}, request, req.TaskID)
	if err != nil {
		t.Fatalf("durable budget-stop handoff attempted private supervisor recovery: %v", err)
	}
	if resolved.Provider != priorSession.Provider || resolved.ConversationID != priorSession.ConversationID || resolved.PredecessorTaskID != req.TaskID {
		t.Fatalf("resolved continuation = %+v", resolved)
	}

	successor, _ := lifecyclefixture.NewAppTaskInStore(t, store, strings.Repeat("d", 32), false, resolved)
	defer func() {
		if closeErr := successor.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if err = successor.ClaimSession(req.Provider, resolved.ConversationID); err != nil {
		t.Fatalf("successor could not claim budget-stopped session: %v", err)
	}
}

func TestResolvePredecessorValidatesProviderBeforeReleasingSession(t *testing.T) {
	store, td, req := priorfixture.New(t, false, testPriorSession())
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	successor, _ := lifecyclefixture.NewAppTaskInStore(t, store, strings.Repeat("6", 32), false, testPriorSession())
	defer func() {
		if closeErr := successor.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	sealContinuationPredecessorForValidation(t, td, req)
	if claimErr := td.ClaimSession(req.Provider, req.PriorSession.ConversationID); claimErr != nil {
		t.Fatal(claimErr)
	}
	want := errors.New("provider continuation rejected")
	validate := func(predecessor taskspec.TaskRecord, predecessorMeta metarecord.MetaRecord, candidate taskspec.TaskRecord) error {
		if predecessor.TaskID != req.TaskID || predecessorMeta.TaskID != req.TaskID || candidate.Provider != req.Provider {
			t.Fatalf("validator received predecessor=%+v meta=%+v candidate=%+v", predecessor, predecessorMeta, candidate)
		}
		return want
	}
	request, err := admissionrequest.BuildRequest(store.RootID, strings.Repeat("5", 32), req.Provider, req.CanonicalCwd, req.RequestedConfig, []byte("continue"), nil)
	if err != nil {
		t.Fatal(err)
	}
	deps := fixtureContinuationDependencies(t, validate, "").normalized()
	if _, err = taskpriorresolution.ResolvePredecessor(store, taskpriorresolution.PredecessorOptions{Admission: staticAdmissionOptions(deps.withCapturedEnvironment()), Supervisor: supervisorAdmissionOptions(deps, deps.SupervisorOptions)}, request, req.TaskID); !errors.Is(err, want) {
		t.Fatalf("provider continuation failure = %v, want %v", err, want)
	}
	if err = successor.ClaimSession(req.Provider, req.PriorSession.ConversationID); !errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("provider rejection released predecessor session: %v", err)
	}
}

func sealContinuationPredecessorForValidation(t *testing.T, td *taskdir.TaskDir, req *taskspec.TaskRecord) {
	t.Helper()
	start, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	if err = start.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordProviderIdentity(tasksession.SessionIdentity{Provider: req.Provider, ConversationID: req.PriorSession.ConversationID}); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordStarted(0); err != nil {
		t.Fatal(err)
	}
	if err = td.WriteRawFiles("answer\n", ""); err != nil {
		t.Fatal(err)
	}
	if _, err = td.Seal(exitrecord.InvocationStarted, 0, "", predicateref.FixturePredicateRef()); err != nil {
		t.Fatal(err)
	}
	if err = start.Release(); err != nil {
		t.Fatal(err)
	}
	if _, cleanupErr, collectErr := td.Collect(predicateref.FixturePredicateRef()); cleanupErr != nil || collectErr != nil {
		t.Fatalf("preparing terminal predecessor cleanup=%v collect=%v", cleanupErr, collectErr)
	}
}

func fixtureContinuationDependencies(t *testing.T, validate func(taskspec.TaskRecord, metarecord.MetaRecord, taskspec.TaskRecord) error, initialSupervisorExecutable string) Dependencies {
	t.Helper()
	ref := predicateref.PredicateRef{Adapter: "fixture:test", Mode: config.ModeReadOnly, Version: "1", SHA256: taskdigest.ComputeSHA256([]byte("fixture:test"))}
	registration := commonprovider.Registration{
		Description: providercontract.Description{
			ID:               "fixture:test",
			SupportedModes:   []string{config.ModeReadOnly},
			SupportedOptions: []string{providercontract.OptionContinuation},
			Continuation:     providercontract.ContinuationNative,
			ReadOnly:         providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
			Runtime:          providercontract.RuntimeCapability{RequiredFlags: []string{"--fixture"}},
			Discoverable:     true,
		},
		Prepare: providercandidate.ReadyCandidate(func(request taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
			return providerprofile.PreparedProfile{
				Plan:            execution.Plan{Executable: "/usr/bin/true", Directory: request.CanonicalCwd, Predicate: ref},
				ObservedVersion: "fixture-v1",
				Effective:       effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("fixture-config"))},
			}, nil
		}),
		ValidateContinuation: validate,
		Interpreters:         []predicate.Interpreter{preflightcase.Reject(ref)},
	}
	catalog, err := commonprovider.NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	return Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), Catalog: catalog, InitialSupervisorExecutable: initialSupervisorExecutable}
}

func newPrivateBudgetStoppedPredecessor(t *testing.T, store *taskdir.Store) (*taskspec.PriorSession, *taskdir.TaskDir, *taskspec.TaskRecord) {
	t.Helper()
	priorSession := testPriorSession()
	privateConfig := filepath.Join(store.Root, ".supervisor", "pueue.yml")
	td, req := lifecyclefixture.NewAppTaskInStoreWithSupervisorConfig(t, store, strings.Repeat("c", 32), false, priorSession, privateConfig)
	var err error
	setupComplete := false
	var runner *taskdir.StartPermit
	runnerReleased := false
	defer func() {
		if runner != nil && !runnerReleased {
			if releaseErr := runner.Release(); releaseErr != nil {
				t.Error(releaseErr)
			}
		}
		if !setupComplete {
			lifecyclefixture.CloseAppTestTask(t, store, td)
		}
	}()
	if err = td.ClaimSession(req.Provider, priorSession.ConversationID); err != nil {
		t.Fatal(err)
	}
	runner, err = td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	if err = runner.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordStarted(0); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordProviderIdentity(tasksession.SessionIdentity{Provider: req.Provider, ConversationID: priorSession.ConversationID}); err != nil {
		t.Fatal(err)
	}
	if err = runner.Release(); err != nil {
		t.Fatal(err)
	}
	runnerReleased = true
	timeoutproof.Seed(t, td)
	setupComplete = true
	return priorSession, td, req
}

func TestPredecessorTerminatedWaitsForFirstRunnerLease(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	start, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	if err = start.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = td.RecordStarted(0); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := start.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	timeoutproof.Seed(t, td)
	if err = taskpriortermination.PredecessorTerminated(store.Root, td, req, observationSupervisorOptions(pueue.Options{}, installation.ExecutableLookup{}, nil)); !errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("active first-turn runner was eligible for continuation: %v", err)
	}
}

func TestContinuationClaimRetainedWithoutTerminalEvidenceOrAfterActiveRun(t *testing.T) {
	store, td, req := priorfixture.New(t, false, testPriorSession())
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	successor, _ := lifecyclefixture.NewAppTaskInStore(t, store, strings.Repeat("1", 32), false, testPriorSession())
	defer func() {
		closeErr := successor.Close()
		if closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if err := td.ClaimSession(req.Provider, req.PriorSession.ConversationID); err != nil {
		t.Fatal(err)
	}
	if err := handoff.Release(td, req, nil); err != nil {
		t.Fatalf("unknown continuation outcome changed the claim: %v", err)
	}
	if err := successor.ClaimSession(req.Provider, req.PriorSession.ConversationID); !errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("unknown continuation did not retain claim: %v", err)
	}
	permit, err := td.PrepareStart(0)
	if err != nil {
		t.Fatal(err)
	}
	if err = permit.Consume(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := permit.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	outcome := &taskoutcome.OutcomeRecord{EvidenceSHA256: taskdigest.ComputeSHA256([]byte("unpublished"))}
	if err = handoff.Release(td, req, outcome); !errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("active runner was not retained: %v", err)
	}
	if err = successor.ClaimSession(req.Provider, req.PriorSession.ConversationID); !errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("active runner claim changed after failed release: %v", err)
	}
}

func TestRunProviderUnknownOutcomeRetainsContinuation(t *testing.T) {
	store, td, req := priorfixture.New(t, false, testPriorSession())
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	successor, _ := lifecyclefixture.NewAppTaskInStore(t, store, strings.Repeat("7", 32), false, testPriorSession())
	defer func() {
		if closeErr := successor.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if err := td.ClaimSession(req.Provider, req.PriorSession.ConversationID); err != nil {
		t.Fatal(err)
	}
	profile := fixtureturn.ExecutionProfile(req, "/usr/bin/true", nil)
	profile.Identity = func(tasksession.SessionExpectation, func(tasksession.SessionIdentity) error) (exectransport.IdentityObserver, error) {
		return nil, errInjectedIdentity
	}
	result := runProvider(controlresponse.New("dispatch"), store, td, req, profile, nil, nil, Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), PrepareProfile: func(taskspec.TaskRecord) (PreparedProfile, error) {
		return profile, nil
	}})
	if result.code != 1 || !errors.Is(result.err, errInjectedIdentity) || result.response.Outcome != nil {
		t.Fatalf("unknown provider outcome was not retained: %+v", result)
	}
	if err := successor.ClaimSession(req.Provider, req.PriorSession.ConversationID); !errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("unknown provider outcome freed session: %v", err)
	}
}

func TestContinuationSessionSerializesOverlappingSuccessors(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	prior := testPriorSession()
	owner, ownerReq := lifecyclefixture.NewAppTaskInStore(t, store, strings.Repeat("6", 32), true, prior)
	defer func() {
		if closeErr := owner.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if _, cleanupErr, collectErr := owner.Collect(predicateref.FixturePredicateRef()); cleanupErr != nil || collectErr != nil {
		t.Fatalf("preparing session owner winner cleanup=%v collect=%v", cleanupErr, collectErr)
	}
	winner, err := owner.Inspect()
	if err != nil || winner.Outcome == nil {
		t.Fatalf("inspecting session owner winner: inspection=%+v err=%v", winner, err)
	}
	if err = owner.ClaimSession(ownerReq.Provider, ownerReq.PriorSession.ConversationID); err != nil {
		t.Fatal(err)
	}
	if err = handoff.Release(owner, ownerReq, winner.Outcome); err != nil {
		t.Fatal(err)
	}
	first, firstReq := lifecyclefixture.NewAppTaskInStore(t, store, strings.Repeat("2", 32), false, prior)
	second, secondReq := lifecyclefixture.NewAppTaskInStore(t, store, strings.Repeat("3", 32), false, prior)
	defer func() {
		if err := first.Close(); err != nil {
			t.Error(err)
		}
	}()
	defer func() {
		if err := second.Close(); err != nil {
			t.Error(err)
		}
	}()
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go claimContinuationAfter(start, results, &wg, first, firstReq)
	go claimContinuationAfter(start, results, &wg, second, secondReq)
	close(start)
	wg.Wait()
	close(results)
	claimed, busy, unexpected := countSessionAdmissionResults(results)
	if unexpected != nil {
		t.Fatalf("overlapping successor returned unexpected error: %v", unexpected)
	}
	if claimed != 1 || busy != 1 {
		t.Fatalf("session admission was not serialized: claimed=%d busy=%d", claimed, busy)
	}
}

func claimContinuationAfter(start <-chan struct{}, results chan<- error, wg *sync.WaitGroup, td *taskdir.TaskDir, req *taskspec.TaskRecord) {
	defer wg.Done()
	<-start
	results <- td.ClaimSession(req.Provider, req.PriorSession.ConversationID)
}

func countSessionAdmissionResults(results <-chan error) (claimed, busy int, unexpected error) {
	for err := range results {
		switch {
		case err == nil:
			claimed++
		case errors.Is(err, task.ErrSessionBusy):
			busy++
		default:
			unexpected = err
		}
	}
	return claimed, busy, unexpected
}

func TestContinuationReleaseFailurePreservesWinnerAndRetries(t *testing.T) {
	store, td, req := priorfixture.New(t, false, testPriorSession())
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	successor, _ := lifecyclefixture.NewAppTaskInStore(t, store, strings.Repeat("4", 32), false, testPriorSession())
	defer func() {
		closeErr := successor.Close()
		if closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if err := td.ClaimSession(req.Provider, req.PriorSession.ConversationID); err != nil {
		t.Fatal(err)
	}
	rewriteAppProviderExecutable(t, td, "/usr/bin/printf")
	releaseErr := errors.New("release durability failed")
	store.SetFaultInjector(&releaseOnlyFailureInjector{err: releaseErr})
	profile := fixtureturn.ExecutionProfile(req, "/usr/bin/printf", []string{"answer\n"})
	result := runProvider(controlresponse.New("dispatch"), store, td, req, profile, nil, nil, Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), PrepareProfile: func(taskspec.TaskRecord) (PreparedProfile, error) {
		return profile, nil
	}})
	if result.code != 1 || !errors.Is(result.err, releaseErr) {
		t.Fatalf("release failure was not operational: %+v", result)
	}
	if result.response.Outcome == nil || result.response.Publication != task.PublicationCommitted.String() {
		t.Fatalf("release failure lost terminal winner: %+v", result.response)
	}
	if err := successor.ClaimSession(req.Provider, req.PriorSession.ConversationID); !errors.Is(err, task.ErrSessionBusy) {
		t.Fatalf("failed release freed session: %v", err)
	}
	store.SetFaultInjector(nil)
	retry := runRunner(runnerargs.Values{Root: store.Root, TaskID: req.TaskID}, Dependencies{ResourceChecker: resourcecheck.Clear()})
	if retry.code != 0 || retry.err != nil || retry.response.Outcome == nil {
		t.Fatalf("terminal release retry failed: %+v", retry)
	}
	if err := successor.ClaimSession(req.Provider, req.PriorSession.ConversationID); err != nil {
		t.Fatalf("successor could not claim after release retry: %v", err)
	}
}

func testPriorSession() *taskspec.PriorSession {
	return &taskspec.PriorSession{Provider: "fixture:test", ConversationID: "continuation", PredecessorTaskID: strings.Repeat("a", 32)}
}

func rewriteAppProviderExecutable(t *testing.T, td *taskdir.TaskDir, executable string) {
	t.Helper()
	canonical, err := filepath.EvalSymlinks(executable)
	if err == nil {
		executable = canonical
	}
	path := filepath.Join(td.Dir, "meta.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var meta metarecord.MetaRecord
	if err = json.Unmarshal(data, &meta); err != nil {
		t.Fatal(err)
	}
	meta.ProviderExecutable = executable
	data, err = controlrecord.MarshalCanonical(&meta)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

type releaseOnlyFailureInjector struct {
	faultfixture.BaseFaultInjector
	err error
}

func (i *releaseOnlyFailureInjector) OnLink(_, destination string) error {
	if strings.HasSuffix(destination, ".release.json") {
		return i.err
	}
	return nil
}

var _ taskdir.FaultInjector = (*releaseOnlyFailureInjector)(nil)

var errInjectedIdentity = errors.New("identity setup failed")
