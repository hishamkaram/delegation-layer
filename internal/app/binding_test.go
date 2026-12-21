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

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	admissioninspectionbinding "github.com/hishamkaram/delegation-layer/internal/admission/inspectionbinding"
	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	admissionsubmission "github.com/hishamkaram/delegation-layer/internal/admission/submission"
	admissionprofilefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/profilefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/modelcandidate"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/inspectioncandidate"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/inspectionproof"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/inspectionscope"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/inspectiontasks"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	"github.com/hishamkaram/delegation-layer/internal/config"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	supervisorrunner "github.com/hishamkaram/delegation-layer/internal/supervisor/runner"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func TestModelsCandidatePreparesInCompositionScope(t *testing.T) {
	ambient := os.Environ()
	var receipts [][]string
	catalog := inspectionscope.RecordingCatalog(t, &receipts)
	request := taskspec.TaskRecord{Provider: config.ProviderFixture, CanonicalCwd: t.TempDir()}

	_, err := modelcandidate.Prepare(catalog, nil, t.TempDir(), request)
	var stage *admissionfailure.StageError
	if !errors.Is(err, task.ErrEvidenceFault) || !errors.As(err, &stage) || stage.Stage() != "prepare-provider" || len(receipts) != 0 {
		t.Fatalf("uncaptured models scope = %v, receipts=%q", err, receipts)
	}

	for _, environment := range [][]string{{"PATH=/caller-bin", "HOME=/caller-home"}, {}} {
		receipts = nil
		_, err = modelcandidate.Prepare(catalog, environment, t.TempDir(), request)
		if !errors.Is(err, providercontract.ErrAuthenticationBlocked) || !errors.As(err, &stage) || stage.Stage() != "prepare-provider" {
			t.Fatalf("models preparation failure changed stage: %v", err)
		}
		if len(receipts) != 1 || receipts[0] == nil || !slices.Equal(receipts[0], environment) {
			t.Fatalf("models preparation received %q, want %q", receipts, environment)
		}
	}
	if !slices.Equal(os.Environ(), ambient) {
		t.Fatal("models preparation changed the process environment")
	}
}

func TestInspectionWorkerScopeSelectsBindingEnvironment(t *testing.T) {
	ambient := os.Environ()
	caller := []string{"PATH=/caller-bin", "HOME=/caller-home"}
	binding := []string{"PATH=/binding-bin", "HOME=/binding-home"}
	var receipts [][]string
	deps := Dependencies{
		ResourceChecker: resourcecheck.Clear(),
		Catalog:         inspectionscope.RecordingCatalog(t, &receipts),
		Environment:     caller,
		PrepareCandidate: func(_ taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
			receipts = append(receipts, slices.Clone(environment))
			return providercandidate.ProfileCandidate{}, providercontract.ErrAuthenticationBlocked
		},
	}
	scoped, err := scopedDependencies(deps, binding, true)
	admissionprofilefixture.RequireAppTest(t, err)
	if !slices.Equal(scoped.Environment, binding) || !slices.Equal(deps.Environment, caller) {
		t.Fatalf("worker scope = %q, caller = %q", scoped.Environment, deps.Environment)
	}

	request := taskspec.TaskRecord{Provider: config.ProviderFixture, CanonicalCwd: t.TempDir()}
	if _, err = modelcandidate.Prepare(scoped.Catalog, scoped.Environment, t.TempDir(), request); !errors.Is(err, providercontract.ErrAuthenticationBlocked) {
		t.Fatalf("worker models preparation = %v", err)
	}
	if _, err = prepareInspectionWorkerCandidate(scoped, t.TempDir(), request, nil); !errors.Is(err, providercontract.ErrAuthenticationBlocked) {
		t.Fatalf("worker runtime preparation = %v", err)
	}
	if len(receipts) != 2 || !slices.Equal(receipts[0], binding) || !slices.Equal(receipts[1], binding) {
		t.Fatalf("worker preparations received %q, want binding scope %q", receipts, binding)
	}

	unrecorded, err := scopedDependencies(deps, nil, false)
	admissionprofilefixture.RequireAppTest(t, err)
	if !slices.Equal(unrecorded.Environment, caller) {
		t.Fatalf("unrecorded binding scope = %q, want caller %q", unrecorded.Environment, caller)
	}
	if _, err = scopedDependencies(deps, []string{"PATH=/a", "PATH=/b"}, true); err == nil {
		t.Fatal("worker accepted an invalid recorded binding scope")
	}
	if !slices.Equal(os.Environ(), ambient) {
		t.Fatal("worker scope selection changed the process environment")
	}
}

func TestSupervisorControlScopeBindsCapturedEnvironmentOnly(t *testing.T) {
	t.Setenv("HOME", "/ambient-home")
	caller := []string{"HOME=/caller-home", "PATH=/caller-bin", "PROVIDER_SECRET=hidden"}
	captured := Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: caller}
	want := []string{"HOME=/caller-home", "PATH=/caller-bin"}
	if got := captured.supervisorControlScope().Environment; !slices.Equal(got, want) {
		t.Fatalf("captured control scope = %q, want %q", got, want)
	}
	if got := captured.storeDependencies().supervisorOptions.Environment; !slices.Equal(got, want) {
		t.Fatalf("store observation control scope = %q, want %q", got, want)
	}
	if got := supervisorControlOptions(captured).Environment; !slices.Equal(got, want) {
		t.Fatalf("supervisor command control scope = %q, want %q", got, want)
	}
	if got := (Dependencies{ResourceChecker: resourcecheck.Clear()}).supervisorControlScope().Environment; got != nil {
		t.Fatalf("standalone control scope = %q, want pueue's nil default", got)
	}
	explicit := Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: caller, SupervisorOptions: pueue.Options{Environment: []string{}}}
	if got := explicit.supervisorControlScope().Environment; got == nil || len(got) != 0 {
		t.Fatalf("explicit empty control environment changed: %#v", got)
	}
}

func TestPrepareExistingCandidateUsesCatalogHistoricalHook(t *testing.T) {
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	request := taskspec.TaskRecord{
		Provider:     config.ProviderFixture,
		Mode:         config.ModeReadOnly,
		CanonicalCwd: workspace,
		RequestedConfig: taskrequest.TaskConfig{
			Permission: config.ModeReadOnly,
		},
	}
	var prepareCalls, existingCalls int
	catalog := inspectioncandidate.HistoricalCatalog(t, workspace, &prepareCalls, &existingCalls)
	deps := (Dependencies{
		ResourceChecker: resourcecheck.Clear(),
		Environment:     os.Environ(),
		Catalog:         catalog,
		PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
			prepareCalls++
			profile := inspectioncandidate.HistoricalProfile(workspace, predicateref.FixturePredicateRef(), "portable")
			return profile, nil
		},
	}).normalized()
	candidate, facts, err := admissionProfiles(deps).ExistingContext(context.Background(), root, request, metarecord.MetaRecord{})
	if err != nil {
		t.Fatal(err)
	}
	if existingCalls != 1 || prepareCalls != 0 {
		t.Fatalf("historical catalog hook calls: existing=%d prepare=%d", existingCalls, prepareCalls)
	}
	if candidate.Finalize == nil || facts != nil {
		t.Fatalf("historical candidate was not reconstructed cleanly: candidate=%+v facts=%s", candidate, facts)
	}
}

func TestRefreshAdmissionCandidateUsesCurrentRuntimeDefinition(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	request := inspectionfixture.NewInspectionRequest(t, store)
	admitted := inspectioncandidate.Runtime(t, request, "provider-old", "--run")
	current := inspectioncandidate.Runtime(t, request, "provider-new", "--run")
	refreshed, err := admissionProfiles(Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
		return current, nil
	}}).Refresh(store.Root, request, admitted)
	if err != nil {
		t.Fatal(err)
	}
	if refreshed.Inspection == nil || refreshed.Inspection.Runtime == nil || refreshed.Inspection.Runtime.Executable != current.Inspection.Runtime.Executable {
		t.Fatalf("admission candidate did not refresh runtime identity: %+v", refreshed.Inspection)
	}
}

func TestRefreshAdmissionCandidateRejectsCapabilityContractDrift(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	request := inspectionfixture.NewInspectionRequest(t, store)
	admitted := inspectioncandidate.Runtime(t, request, "provider-old", "--run")
	changed := inspectioncandidate.Runtime(t, request, "provider-new", "--changed")
	_, err := admissionProfiles(Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
		return changed, nil
	}}).Refresh(store.Root, request, admitted)
	if !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("capability contract drift was accepted: %v", err)
	}
}

func TestMarkerlessRuntimeInspectionRejectsHistoricalCapabilityDrift(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	request := inspectionfixture.NewInspectionRequest(t, store)
	oldPath := filepath.Join(t.TempDir(), "provider-old")
	oldSHA := strings.Repeat("a", 64)
	oldDefinition, err := providerinspection.NewRuntimeInspectionDefinition(
		providercli.CLIInfo{Path: oldPath, SHA256: oldSHA}, request.CanonicalCwd, []string{"LANG=C"},
		providercontract.RuntimeCapability{HelpArgs: []string{"--help"}, RequiredFlags: []string{"--run"}},
	)
	admissionprofilefixture.RequireAppTest(t, err)
	_, oldDigest, err := oldDefinition.Snapshot()
	admissionprofilefixture.RequireAppTest(t, err)
	supervisor, _ := inspectionfixture.NewBlockingSupervisor(t, store.RootID)
	operation, err := inspectionop.OpenOperation(store, request, inspectioncontract.Binding{
		DefinitionRevision: oldDefinition.Revision,
		DefinitionSHA256:   oldDigest,
		HelperExecutable:   oldPath,
		HelperSHA256:       oldSHA,
		WorkerExecutable:   "/usr/bin/true",
		WorkerSHA256:       strings.Repeat("b", 64),
		Environment:        []string{"LANG=C"},
		Supervisor:         supervisor.Binding(),
	}, time.Unix(100, 0).UTC())
	admissionprofilefixture.RequireAppTest(t, err)
	t.Cleanup(func() { admissionprofilefixture.RequireAppTest(t, operation.Close()) })
	queuedCandidate := providercandidate.ProfileCandidate{Directory: request.CanonicalCwd, Inspection: &oldDefinition}
	admissionprofilefixture.RequireAppTest(t, admissioninspectionbinding.ValidateInspectionCandidate(context.Background(), operation, request, queuedCandidate))
	changedDefinition, err := providerinspection.NewRuntimeInspectionDefinition(
		providercli.CLIInfo{Path: oldPath, SHA256: oldSHA}, request.CanonicalCwd, []string{"LANG=C"},
		providercontract.RuntimeCapability{HelpArgs: []string{"--help"}, RequiredFlags: []string{"--changed"}},
	)
	admissionprofilefixture.RequireAppTest(t, err)
	changedCandidate := providercandidate.ProfileCandidate{Directory: request.CanonicalCwd, Inspection: &changedDefinition}
	admissionprofilefixture.RequireAppTest(t, admissioninspectionbinding.ValidateInspectionCandidate(context.Background(), operation, request, changedCandidate))
	start, err := operation.ClaimStart(time.Unix(101, 0).UTC())
	admissionprofilefixture.RequireAppTest(t, err)
	admissionprofilefixture.RequireAppTest(t, start.Consume())
	admissionprofilefixture.RequireAppTest(t, operation.RecordReceipt(1))
	changedCapability, err := providerinspection.RuntimeCapabilityDigest(changedDefinition)
	admissionprofilefixture.RequireAppTest(t, err)
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{
		Executable: oldPath, Version: "provider-old", SHA256: oldSHA, CapabilitySHA256: changedCapability,
	}, nil)
	admissionprofilefixture.RequireAppTest(t, err)
	admissionprofilefixture.RequireAppTest(t, operation.Complete(inspectioncontract.ResultEligible, facts, time.Unix(102, 0).UTC()))
	admissionprofilefixture.RequireAppTest(t, operation.RecordWorkerSuccess(1))

	newPath := filepath.Join(t.TempDir(), "provider-new")
	newSHA := strings.Repeat("c", 64)
	currentDefinition, err := providerinspection.NewRuntimeInspectionDefinition(providercli.CLIInfo{Path: newPath, SHA256: newSHA}, request.CanonicalCwd, []string{"LANG=C"}, providercontract.RuntimeCapability{HelpArgs: []string{"--help"}, RequiredFlags: []string{"--changed"}})
	admissionprofilefixture.RequireAppTest(t, err)
	candidate := providercandidate.ProfileCandidate{Directory: request.CanonicalCwd, Inspection: &currentDefinition}
	admissionprofilefixture.RequireAppTest(t, admissioninspectionbinding.ValidateInspectionCandidate(context.Background(), operation, request, candidate))

	changedDefinition, err = providerinspection.NewRuntimeInspectionDefinition(
		providercli.CLIInfo{Path: newPath, SHA256: newSHA}, request.CanonicalCwd, []string{"LANG=C"},
		providercontract.RuntimeCapability{HelpArgs: []string{"--help"}, RequiredFlags: []string{"--different"}},
	)
	admissionprofilefixture.RequireAppTest(t, err)
	candidate.Inspection = &changedDefinition
	if err = admissioninspectionbinding.ValidateInspectionCandidate(context.Background(), operation, request, candidate); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("markerless runtime capability drift was accepted: %v", err)
	}
}

func TestPrepareMatchedProfileForRunnerRejectsChangedCustomInspectionWorker(t *testing.T) {
	fixture := inspectionproof.New(t, true)
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
		return fixture.Candidate(), nil
	}}
	if _, err := prepareMatchedProfileForRunner(deps, fixture.Store.Root, fixture.Request, fixture.Meta, fixture.Store, fixture.WorkerPath(), ""); err != nil {
		t.Fatalf("unchanged custom inspection worker was rejected: %v", err)
	}

	otherWorker := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "other-worker")
	inspectionproof.WriteExecutable(t, otherWorker, []byte("different custom worker"))
	if _, err := prepareMatchedProfileForRunner(deps, fixture.Store.Root, fixture.Request, fixture.Meta, fixture.Store, otherWorker, ""); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("changed custom inspection worker crossed provider admission: %v", err)
	}
}

func TestPrepareMatchedProfileForRunnerRejectsStateRunnerSuccessorForCustomInspection(t *testing.T) {
	fixture := inspectionproof.New(t, true)
	fixture.Meta.RunnerExecutable = fixture.WorkerPath()
	fixture.Meta.RunnerOwnership = metarecord.RunnerOwnershipCustom
	stateRunner := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	execfixture.WriteExecutable(t, stateRunner, "selected installed worker")
	var err error
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
		return fixture.Candidate(), nil
	}}
	if _, err = prepareMatchedProfileForRunner(deps, fixture.Store.Root, fixture.Request, fixture.Meta, fixture.Store, stateRunner, metarecord.RunnerOwnershipCustom); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("state-root successor crossed custom inspection binding: %v", err)
	}
}

func TestInspectionFinalizerCannotExpandDirectoryOrWritableRoots(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	request := inspectionfixture.NewInspectionRequest(t, store)
	allowed := filepath.Join(filepath.Dir(request.CanonicalCwd), "provider-cache")
	candidate := providercandidate.ProfileCandidate{
		Directory:     request.CanonicalCwd,
		WritableRoots: []string{allowed},
		Finalize: func(json.RawMessage, time.Time) (providerprofile.PreparedProfile, error) {
			return inspectioncandidate.Profile(request, filepath.Join(filepath.Dir(request.CanonicalCwd), "other-workspace"), []string{allowed}), nil
		},
	}
	if profile, err := admissionprofile.FinalizeCandidate(candidate, request, nil); profile.Plan.Executable != "" || !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("finalizer changed cwd: profile=%+v err=%v", profile, err)
	}

	candidate.Finalize = func(json.RawMessage, time.Time) (providerprofile.PreparedProfile, error) {
		return inspectioncandidate.Profile(request, request.CanonicalCwd, []string{allowed, filepath.Join(filepath.Dir(request.CanonicalCwd), "expanded-cache")}), nil
	}
	if profile, err := admissionprofile.FinalizeCandidate(candidate, request, nil); profile.Plan.Executable != "" || !errors.Is(err, providercontract.ErrProfileUnavailable) {
		t.Fatalf("finalizer expanded writable roots: profile=%+v err=%v", profile, err)
	}
	inspectiontasks.RequireNone(t, store)
}

func TestStoredInspectionProofBindsFullRequestAndProfileAndWorkerSuccess(t *testing.T) {
	fixture := inspectionproof.New(t, true)
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
		return fixture.Candidate(), nil
	}}
	profile, err := prepareMatchedProfile(deps, fixture.Store.Root, fixture.Request, fixture.Meta)
	if err != nil {
		t.Fatal(err)
	}
	if profile.Plan.Directory != fixture.Request.CanonicalCwd || fixture.Finalizations() != 1 || fixture.Projections() != 0 {
		t.Fatalf("valid proof crossed wrong callback boundary: profile=%+v finalizers=%d projectors=%d", profile, fixture.Finalizations(), fixture.Projections())
	}
	inspectiontasks.RequireNone(t, fixture.Store)
}

func TestStoredInspectionProofRejectsChangedBindingsBeforeFinalize(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*inspectionproof.Fixture, *taskspec.TaskRecord, *metarecord.MetaRecord, *providercandidate.ProfileCandidate) error
	}{
		{
			name: "full request",
			mutate: func(_ *inspectionproof.Fixture, request *taskspec.TaskRecord, _ *metarecord.MetaRecord, _ *providercandidate.ProfileCandidate) error {
				request.RequestedConfig.Model = "changed-request"
				return nil
			},
		},
		{
			name: "definition",
			mutate: func(_ *inspectionproof.Fixture, _ *taskspec.TaskRecord, _ *metarecord.MetaRecord, candidate *providercandidate.ProfileCandidate) error {
				definition := *candidate.Inspection
				definition.Arguments = []string{"--changed"}
				candidate.Inspection = &definition
				return nil
			},
		},
		{
			name: "helper hash",
			mutate: func(_ *inspectionproof.Fixture, _ *taskspec.TaskRecord, _ *metarecord.MetaRecord, candidate *providercandidate.ProfileCandidate) error {
				definition := *candidate.Inspection
				definition.ExecutableSHA256 = taskdigest.ComputeSHA256([]byte("changed-helper"))
				candidate.Inspection = &definition
				return nil
			},
		},
		{
			name: "supervisor binding",
			mutate: func(_ *inspectionproof.Fixture, _ *taskspec.TaskRecord, meta *metarecord.MetaRecord, _ *providercandidate.ProfileCandidate) error {
				meta.SupervisorConfig.ConfigDigest = taskdigest.ComputeSHA256([]byte("changed-supervisor"))
				return nil
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			fixture := inspectionproof.New(t, true)
			request := fixture.Request
			meta := fixture.Meta
			candidate := fixture.Candidate()
			if err := test.mutate(fixture, &request, &meta, &candidate); err != nil {
				t.Fatal(err)
			}
			deps := Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
				return candidate, nil
			}}
			profile, err := prepareMatchedProfile(deps, fixture.Store.Root, request, meta)
			if profile.Plan.Executable != "" || !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("changed %s was accepted: profile=%+v err=%v", test.name, profile, err)
			}
			if fixture.Finalizations() != 0 || fixture.Projections() != 0 {
				t.Fatalf("changed %s crossed finalizer/native boundary: finalizers=%d projectors=%d", test.name, fixture.Finalizations(), fixture.Projections())
			}
			inspectiontasks.RequireNone(t, fixture.Store)
		})
	}
}

func TestStoredInspectionProofSurvivesWorkerUpgrade(t *testing.T) {
	for _, test := range []struct {
		name   string
		mutate func(string) error
	}{
		{
			name: "worker replaced in place",
			mutate: func(path string) error {
				return os.WriteFile(path, []byte("upgraded worker bytes"), 0o700)
			},
		},
		{
			name:   "old package removed",
			mutate: os.Remove,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := inspectionproof.New(t, true)
			if err := test.mutate(fixture.WorkerPath()); err != nil {
				t.Fatal(err)
			}
			deps := Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
				return fixture.Candidate(), nil
			}}
			profile, err := prepareMatchedProfile(deps, fixture.Store.Root, fixture.Request, fixture.Meta)
			if err != nil {
				t.Fatalf("completed inspection proof did not survive worker upgrade: %v", err)
			}
			if profile.Plan.Directory != fixture.Request.CanonicalCwd || fixture.Finalizations() != 1 || fixture.Projections() != 0 {
				t.Fatalf("upgraded worker changed proof use: profile=%+v finalizers=%d projectors=%d", profile, fixture.Finalizations(), fixture.Projections())
			}
			inspectiontasks.RequireNone(t, fixture.Store)
		})
	}
}

func TestStoredInspectionProofAcceptsSupervisorInstallProvenanceUpgrade(t *testing.T) {
	fixture := inspectionproof.New(t, true)
	meta := fixture.Meta
	meta.SupervisorConfig.ClientExecutable = "/new/install/bin/pueue"
	meta.SupervisorConfig.ClientSHA256 = taskdigest.ComputeSHA256([]byte("new pueue client"))
	meta.SupervisorConfig.DaemonExecutable = "/new/install/libexec/pueued"
	meta.SupervisorConfig.DaemonSHA256 = taskdigest.ComputeSHA256([]byte("new pueued daemon"))
	meta.SupervisorConfig.ObservedVersion = "pueue 4.1.0"
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
		return fixture.Candidate(), nil
	}}
	profile, err := prepareMatchedProfile(deps, fixture.Store.Root, fixture.Request, meta)
	if err != nil {
		t.Fatalf("compatible supervisor install upgrade rejected completed proof: %v", err)
	}
	if profile.Plan.Directory != fixture.Request.CanonicalCwd || fixture.Finalizations() != 1 || fixture.Projections() != 0 {
		t.Fatalf("compatible supervisor install changed proof use: profile=%+v finalizers=%d projectors=%d", profile, fixture.Finalizations(), fixture.Projections())
	}
}

func TestMissingInspectionProofRefusesBeforeNativeOrFinalize(t *testing.T) {
	fixture := inspectionproof.New(t, false)
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
		return fixture.Candidate(), nil
	}}
	profile, err := prepareMatchedProfile(deps, fixture.Store.Root, fixture.Request, fixture.Meta)
	if profile.Plan.Executable != "" || !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing proof was accepted: profile=%+v err=%v", profile, err)
	}
	if fixture.Finalizations() != 0 || fixture.Projections() != 0 {
		t.Fatalf("missing proof crossed callback boundary: finalizers=%d projectors=%d", fixture.Finalizations(), fixture.Projections())
	}
	inspectiontasks.RequireNone(t, fixture.Store)
}

func TestBadInspectionProofRefusesBeforeNativeOrFinalize(t *testing.T) {
	fixture := inspectionproof.New(t, true)
	candidate := fixture.Candidate()
	definition := *candidate.Inspection
	definition.Revision = "refreshed-definition"
	candidate.Inspection = &definition
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), Environment: os.Environ(), PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
		return candidate, nil
	}}
	profile, err := prepareMatchedProfile(deps, fixture.Store.Root, fixture.Request, fixture.Meta)
	if profile.Plan.Executable != "" || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("bad proof was accepted: profile=%+v err=%v", profile, err)
	}
	if fixture.Finalizations() != 0 || fixture.Projections() != 0 {
		t.Fatalf("bad proof crossed callback boundary: finalizers=%d projectors=%d", fixture.Finalizations(), fixture.Projections())
	}
	inspectiontasks.RequireNone(t, fixture.Store)
}

func TestOrdinarySubmissionRemainsBoundToInspectedRunner(t *testing.T) {
	fixture := inspectionproof.New(t, true)
	td := &taskdir.TaskDir{Dir: filepath.Join(fixture.Store.Root, "tasks", fixture.Request.TaskID)}
	if err := admissionsubmission.ValidateSubmissionRunner(submissionValidationStore(Dependencies{ResourceChecker: resourcecheck.Clear()}), td, &fixture.Request, &fixture.Meta, fixture.WorkerPath(), fixture.WorkerPath()); err != nil {
		t.Fatalf("admitted worker was rejected: %v", err)
	}
	if err := admissionsubmission.ValidateSubmissionRunner(submissionValidationStore(Dependencies{ResourceChecker: resourcecheck.Clear()}), td, &fixture.Request, &fixture.Meta, fixture.Candidate().Inspection.Executable, fixture.Candidate().Inspection.Executable); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("different runner crossed binding: %v", err)
	}
}

func TestManagedRetryAcceptsCurrentRunnerAfterInspectionWorkerUpgrade(t *testing.T) {
	fixture := inspectionproof.New(t, true)
	td := &taskdir.TaskDir{Dir: filepath.Join(fixture.Store.Root, "tasks", fixture.Request.TaskID)}
	meta := fixture.Meta
	meta.RunnerExecutable = filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	meta.RunnerOwnership = metarecord.RunnerOwnershipManaged
	source := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	execfixture.WriteExecutable(t, source, "current managed runner")
	currentRunner := source
	var err error
	if err = supervisorrunner.ValidateManagedRetryRunnerContext(t.Context(), td, &meta, currentRunner, applaunch.RunnerRepairTarget(
		t, currentRunner,
	),
	); err != nil {
		t.Fatalf("managed retry rejected the verified current runner: %v", err)
	}
	if err = admissionsubmission.ValidateSubmissionRunner(submissionValidationStore(Dependencies{ResourceChecker: resourcecheck.Clear()}), td, &fixture.Request, &meta, currentRunner, currentRunner); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("strict submission accepted a runner that differs from the immutable historical binding: %v", err)
	}
	custom := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "custom-runner")
	execfixture.WriteExecutable(t, custom, "custom runner")
	if err = supervisorrunner.ValidateManagedRetryRunnerContext(t.Context(), td, &meta, custom, applaunch.RunnerRepairTarget(
		t, currentRunner,
	),
	); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("managed retry accepted an unverified custom executable: %v", err)
	}
}

func TestManagedRetryProofAcceptsVerifiedStateRootSuccessor(t *testing.T) {
	fixture := inspectionproof.WithOwnership(t, true, metarecord.RunnerOwnershipManaged)
	td := &taskdir.TaskDir{Dir: filepath.Join(fixture.Store.Root, "tasks", fixture.Request.TaskID)}
	source := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	execfixture.WriteExecutable(t, source, "current managed inspection worker")
	runner := source
	var err error
	meta := fixture.Meta
	meta.RunnerExecutable = runner
	meta.RunnerOwnership = metarecord.RunnerOwnershipManaged
	if err = admissionsubmission.ValidateManagedRetrySubmissionRunner(submissionValidationStore(Dependencies{ResourceChecker: resourcecheck.Clear()}), td, &fixture.Request, &meta, runner, runner); err != nil {
		t.Fatalf("proof-only managed retry rejected a verified state-root successor: %v", err)
	}
}

func TestManagedRetrySubmissionRequiresInspectionUpgradeAuthority(t *testing.T) {
	fixture := inspectionproof.WithOwnership(t, false, metarecord.RunnerOwnershipManaged)
	oldSource := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	execfixture.WriteExecutable(t, oldSource, "old managed runner")
	oldRunner := oldSource
	var err error
	currentSource := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	execfixture.WriteExecutable(t, currentSource, "current managed runner")
	currentRunner := currentSource
	meta := fixture.Meta
	meta.RunnerExecutable = oldRunner
	td, err := fixture.Store.CreateTask(fixture.Request.TaskID, &fixture.Request, []byte("inspection brief"), &meta)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := td.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if err = admissionsubmission.ValidateManagedRetrySubmissionRunner(submissionValidationStore(Dependencies{ResourceChecker: resourcecheck.Clear()}), td, &fixture.Request, &meta, currentRunner, currentRunner); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("legacy retry without ownership metadata crossed inspection binding: %v", err)
	}
	meta.RunnerOwnership = metarecord.RunnerOwnershipManaged
	if err = admissionsubmission.ValidateManagedRetrySubmissionRunner(submissionValidationStore(Dependencies{ResourceChecker: resourcecheck.Clear()}), td, &fixture.Request, &meta, currentRunner, currentRunner); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("managed retry crossed inspection binding without authorization: %v", err)
	}
	fixture.RequireManagedUpgrade(t)
	if err = admissionsubmission.ValidateManagedRetrySubmissionRunner(submissionValidationStore(Dependencies{ResourceChecker: resourcecheck.Clear()}), td, &fixture.Request, &meta, currentRunner, currentRunner); err != nil {
		t.Fatalf("authorized managed retry was rejected: %v", err)
	}
}

func TestSubmissionAcceptsAuthorizedManagedInspectionWorkerSuccessor(t *testing.T) {
	fixture := inspectionproof.WithOwnership(t, false, metarecord.RunnerOwnershipManaged)
	td := &taskdir.TaskDir{Dir: filepath.Join(fixture.Store.Root, "tasks", fixture.Request.TaskID)}
	meta := fixture.Meta
	source := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	execfixture.WriteExecutable(t, source, "current managed inspection worker")
	currentRunner := source
	var err error
	meta.RunnerExecutable = currentRunner
	meta.RunnerOwnership = metarecord.RunnerOwnershipManaged
	if err = admissionsubmission.ValidateSubmissionRunner(submissionValidationStore(Dependencies{ResourceChecker: resourcecheck.Clear()}), td, &fixture.Request, &meta, currentRunner, currentRunner); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("unapproved inspection worker successor was accepted: %v", err)
	}
	fixture.RequireManagedUpgrade(t)
	if err = admissionsubmission.ValidateSubmissionRunner(submissionValidationStore(Dependencies{ResourceChecker: resourcecheck.Clear()}), td, &fixture.Request, &meta, currentRunner, currentRunner); err != nil {
		t.Fatalf("authorized managed inspection worker successor was rejected: %v", err)
	}

	customMeta := meta
	customMeta.RunnerOwnership = metarecord.RunnerOwnershipCustom
	if err = admissionsubmission.ValidateSubmissionRunner(submissionValidationStore(Dependencies{ResourceChecker: resourcecheck.Clear()}), td, &fixture.Request, &customMeta, currentRunner, currentRunner); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("inspection migration authority bypassed custom task ownership: %v", err)
	}
}

func TestOrdinarySubmissionRemainsBoundWithoutInspectionJournal(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	meta := &metarecord.MetaRecord{RunnerExecutable: "/tmp/recorded-runner"}
	if err := admissionsubmission.ValidateSubmissionRunner(submissionValidationStore(Dependencies{ResourceChecker: resourcecheck.Clear()}), td, req, meta, meta.RunnerExecutable, meta.RunnerExecutable); err != nil {
		t.Fatalf("recorded worker was rejected without inspection evidence: %v", err)
	}
	if err := admissionsubmission.ValidateSubmissionRunner(submissionValidationStore(Dependencies{ResourceChecker: resourcecheck.Clear()}), td, req, meta, "/tmp/other-runner", "/tmp/other-runner"); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("different worker crossed recorded binding without inspection evidence: %v", err)
	}
}
