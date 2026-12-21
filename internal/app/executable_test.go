package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	admissionsubmission "github.com/hishamkaram/delegation-layer/internal/admission/submission"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/app/continuationview"
	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/inspectionproof"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	pueuefixture "github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	supervisorconfig "github.com/hishamkaram/delegation-layer/internal/supervisor/configuration"
	supervisorretry "github.com/hishamkaram/delegation-layer/internal/supervisor/retry"
	supervisorrunneridentity "github.com/hishamkaram/delegation-layer/internal/supervisor/runneridentity"
	supervisorselection "github.com/hishamkaram/delegation-layer/internal/supervisor/selection"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/stoprecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/resumption"
	tasksessionref "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/sessionref"
	tasksuccessorinput "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorinput"
	tasksuccessorrequest "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorrequest"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func TestPrepareAdmissionExecutablesKeepsExplicitRunner(t *testing.T) {
	root := supervisorfixturepaths.CanonicalTempDir(t)
	custom := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "custom-delegate-run")
	execfixture.WriteExecutable(t, custom, "custom runner")
	got, err := prepareAdmissionExecutables(Arguments{Values: commandinput.Values{Runner: custom, PueueConfig: filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "external-pueue.yml")}}, Dependencies{ResourceChecker: resourcecheck.Clear()}, root)
	if err != nil {
		t.Fatal(err)
	}
	if got != custom {
		t.Fatalf("explicit runner changed to %q, want %q", got, custom)
	}
	if _, err = os.Lstat(filepath.Join(root, ".supervisor")); !os.IsNotExist(err) {
		t.Fatalf("custom runner created a state supervisor directory: %v", err)
	}
}

func TestPrepareAdmissionExecutablesRejectsPrivateConfigBeforeInstallingState(t *testing.T) {
	root := supervisorfixturepaths.CanonicalTempDir(t)
	_, err := prepareAdmissionExecutables(Arguments{Values: commandinput.Values{PueueConfig: supervisorroot.ConfigPath(root)}}, Dependencies{ResourceChecker: resourcecheck.Clear()}, root)
	if !errors.Is(err, queueprotocol.ErrConfiguration) {
		t.Fatalf("private config collision error = %v, want configuration error", err)
	}
	if _, err = os.Lstat(filepath.Join(root, ".supervisor")); !os.IsNotExist(err) {
		t.Fatalf("rejected config collision left supervisor state: %v", err)
	}
}

func TestPrepareAdmissionExecutablesUsesSavedPrivateSupervisorPair(t *testing.T) {
	root := supervisorfixturepaths.CanonicalTempDir(t)
	runnerSource := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	execfixture.WriteExecutable(t, runnerSource, "managed runner")
	delegate := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "bin", "delegate")
	execfixture.WriteExecutable(t, delegate, "delegate")
	client, _, _, _ := newOrdinarySubmissionReceiptSupervisor(t)
	t.Cleanup(func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	saved := client.Binding()
	saved.DaemonExecutable = filepath.Join(filepath.Dir(saved.ClientExecutable), "pueued")
	execfixture.WriteExecutable(t, saved.DaemonExecutable, "#!/bin/sh\nexit 0\n")
	saved.ConfigPath = supervisorroot.ConfigPath(root)

	got, err := prepareAdmissionExecutables(Arguments{savedSupervisor: &saved}, Dependencies{
		ResourceChecker:             resourcecheck.Clear(),
		InitialSupervisorExecutable: delegate,
		RunnerExecutable:            runnerSource,
	}, root)
	if err != nil {
		t.Fatal(err)
	}
	if got != runnerSource {
		t.Fatalf("managed runner=%q, want installed %q", got, runnerSource)
	}
	if _, err = os.Lstat(filepath.Join(root, ".supervisor")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("selection wrote supervisor state: %v", err)
	}
}

func TestBuildContinuationArgumentsDoesNotGuessRemovedLegacyRunnerIsManaged(t *testing.T) {
	root := supervisorfixturepaths.CanonicalTempDir(t)
	missing := filepath.Join(root, "removed-install", "delegate-run")
	meta := &metarecord.MetaRecord{RunnerExecutable: missing}
	if _, err := tasksuccessorrequest.BuildContinuationRequest(dispatchRequest(Arguments{Values: commandinput.Values{Config: taskrequest.TaskConfig{Budget: "1m"}}}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), root, &taskspec.TaskRecord{}, meta, nil); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ambiguous removed legacy runner error = %v, want not-exist", err)
	}
	if ownership := supervisorrunneridentity.PersistedRunnerOwnership(root, meta); ownership != metarecord.RunnerOwnershipCustom {
		t.Fatalf("removed legacy runner ownership = %q, want fail-closed custom", ownership)
	}

	execfixture.WriteExecutable(t, missing, "available runner")
	got, err := tasksuccessorrequest.BuildContinuationRequest(dispatchRequest(Arguments{Values: commandinput.Values{Config: taskrequest.TaskConfig{Budget: "1m"}}}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), root, &taskspec.TaskRecord{}, meta, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Selection.Runner != missing {
		t.Fatalf("continuation runner = %q, want saved runner %q", got.Selection.Runner, missing)
	}
	if supervisorselection.RequestedRunnerOwnership(got.Selection) != metarecord.RunnerOwnershipCustom {
		t.Fatalf("available legacy custom runner ownership = %q, want custom", supervisorselection.RequestedRunnerOwnership(got.Selection))
	}
}

func TestBuildContinuationArgumentsFailsWhenCustomRunnerWasRemoved(t *testing.T) {
	root := supervisorfixturepaths.CanonicalTempDir(t)
	missing := filepath.Join(root, "removed-custom-runner", "delegate-run")
	meta := &metarecord.MetaRecord{RunnerExecutable: missing, RunnerOwnership: metarecord.RunnerOwnershipCustom}
	if _, err := tasksuccessorrequest.BuildContinuationRequest(dispatchRequest(Arguments{Values: commandinput.Values{Config: taskrequest.TaskConfig{Budget: "1m"}}}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), root, &taskspec.TaskRecord{}, meta, nil); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("removed custom runner error = %v, want not-exist", err)
	}

	execfixture.WriteExecutable(t, missing, "custom runner")
	got, err := tasksuccessorrequest.BuildContinuationRequest(dispatchRequest(Arguments{Values: commandinput.Values{Config: taskrequest.TaskConfig{Budget: "1m"}}}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), root, &taskspec.TaskRecord{}, meta, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Selection.Runner != missing {
		t.Fatalf("continuation runner = %q, want saved custom runner %q", got.Selection.Runner, missing)
	}
	if supervisorselection.RequestedRunnerOwnership(got.Selection) != metarecord.RunnerOwnershipCustom {
		t.Fatalf("continuation ownership = %q, want custom", supervisorselection.RequestedRunnerOwnership(got.Selection))
	}
}

func TestBuildContinuationArgumentsRefreshesStateRootRunner(t *testing.T) {
	root := supervisorfixturepaths.CanonicalTempDir(t)
	runner := filepath.Join(root, ".supervisor", "delegate-run")
	execfixture.WriteExecutable(t, runner, "old state runner")
	meta := &metarecord.MetaRecord{RunnerExecutable: runner}
	got, err := tasksuccessorrequest.BuildContinuationRequest(dispatchRequest(Arguments{Values: commandinput.Values{Config: taskrequest.TaskConfig{Budget: "1m"}}}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), root, &taskspec.TaskRecord{}, meta, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Selection.Runner != "" {
		t.Fatalf("continuation pinned old state-root runner %q", got.Selection.Runner)
	}
	if supervisorselection.RequestedRunnerOwnership(got.Selection) != metarecord.RunnerOwnershipManaged {
		t.Fatalf("state-root continuation ownership = %q, want managed", supervisorselection.RequestedRunnerOwnership(got.Selection))
	}
}

func TestBuildContinuationArgumentsRefreshesContentAddressedRunner(t *testing.T) {
	root := supervisorfixturepaths.CanonicalTempDir(t)
	source := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	execfixture.WriteExecutable(t, source, "saved runner")
	runner := filepath.Join(root, ".supervisor", "delegate-run-"+strings.Repeat("a", 64))
	execfixture.WriteExecutable(t, runner, "historical owned runner fixture")
	meta := &metarecord.MetaRecord{RunnerExecutable: runner}
	got, err := tasksuccessorrequest.BuildContinuationRequest(dispatchRequest(Arguments{Values: commandinput.Values{Config: taskrequest.TaskConfig{Budget: "1m"}}}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), root, &taskspec.TaskRecord{}, meta, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Selection.Runner != "" {
		t.Fatalf("continuation pinned old content-addressed runner %q", got.Selection.Runner)
	}
	if supervisorselection.RequestedRunnerOwnership(got.Selection) != metarecord.RunnerOwnershipManaged {
		t.Fatalf("content-addressed continuation ownership = %q, want managed", supervisorselection.RequestedRunnerOwnership(got.Selection))
	}
}

func TestLegacyManagedRunnerMigrationSurvivesRemovedInstallation(t *testing.T) {
	root := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "state")
	oldRunner := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "old-install", "delegate-run")
	execfixture.WriteExecutable(t, oldRunner, "old managed runner")
	store, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	td, req, meta := newLegacyRunnerTask(t, store, oldRunner)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)

	if err = td.RecordManagedRunnerMigrationContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(oldRunner); err != nil {
		t.Fatal(err)
	}
	ownership, err := supervisorrunneridentity.RunnerOwnershipForTask(root, td, meta)
	if err != nil || ownership != metarecord.RunnerOwnershipManaged {
		t.Fatalf("legacy runner ownership after installation removal = %q, err=%v", ownership, err)
	}
	requireLegacyRunnerContinuation(t, root, req)
	requireLegacyRunnerTimeoutContinuation(t, root, req, meta, oldRunner, ownership)
	requireLegacyRunnerRetry(t, root, td, meta)
}

func requireLegacyRunnerContinuation(t *testing.T, root string, req *taskspec.TaskRecord) {
	t.Helper()
	loadedReq, loadedMeta, loadedBrief, err := tasksuccessorinput.LoadContinuationInput(root, dispatchRequest(Arguments{Values: commandinput.Values{TaskID: req.TaskID}}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), dispatchOptions(Dependencies{ResourceChecker: resourcecheck.Clear()}, false))
	if err != nil {
		t.Fatal(err)
	}
	continuation, err := tasksuccessorrequest.BuildContinuationRequest(dispatchRequest(Arguments{Values: commandinput.Values{Config: taskrequest.TaskConfig{Budget: "1m"}}}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), root, loadedReq, loadedMeta, loadedBrief)
	if err != nil {
		t.Fatal(err)
	}
	if continuation.Selection.Runner != "" || supervisorselection.RequestedRunnerOwnership(continuation.Selection) != metarecord.RunnerOwnershipManaged {
		t.Fatalf("continuation retained removed legacy runner: %+v", continuation)
	}
}

func requireLegacyRunnerTimeoutContinuation(t *testing.T, root string, req *taskspec.TaskRecord, meta *metarecord.MetaRecord, runner, ownership string) {
	t.Helper()
	commandRunner := resumption.TimeoutContinuationCommandRunner(meta, ownership)
	response := controlresponse.New("status")
	stopRecords := []taskfacts.StopRecord{{Request: &stoprecord.StopRequestRecord{Cause: "budget"}, Observation: &stoprecord.StopObservedRecord{Terminated: true}}}
	continuationview.Offer(&response, root, resumption.TimeoutContinuation(&taskspec.TaskRecord{TaskID: req.TaskID, Provider: "pi:json"}, stopRecords, nativecatalog.New(), tasksessionref.ContinuationSessionObserved, runner, commandRunner, nil, true, true))
	if response.Continuation == nil || !response.Continuation.Resumable || strings.Contains(response.Continuation.ContinueCommand, "--runner") {
		t.Fatalf("migrated legacy timeout continuation = %+v", response.Continuation)
	}
}

func requireLegacyRunnerRetry(t *testing.T, root string, td *taskdir.TaskDir, meta *metarecord.MetaRecord) {
	t.Helper()
	currentRunner := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	execfixture.WriteExecutable(t, currentRunner, "current managed runner")
	refreshed, allowUpgrade, err := supervisorretry.RefreshManagedRetryRunnerContext(t.Context(), supervisorAdmissionSelection(Arguments{}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), currentRunner, root, td, meta)
	if err != nil || !allowUpgrade || refreshed.RunnerOwnership != metarecord.RunnerOwnershipManaged || refreshed.Runner != currentRunner {
		t.Fatalf("migrated legacy retry runner = %+v, allowUpgrade=%v, err=%v", refreshed, allowUpgrade, err)
	}
}

func TestLegacyManagedRetryRecordsOwnershipForContinuation(t *testing.T) {
	root := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "state")
	store, err := taskdir.InitStore(root)
	if err != nil {
		t.Fatal(err)
	}
	oldRunner := filepath.Join(root, ".supervisor", "delegate-run")
	execfixture.WriteExecutable(t, oldRunner, "old managed runner")
	td, req, meta := newLegacyRunnerTask(t, store, oldRunner)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)

	currentRunner := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	execfixture.WriteExecutable(t, currentRunner, "current managed runner")
	refreshed, allowUpgrade, err := supervisorretry.RefreshManagedRetryRunnerContext(t.Context(), supervisorAdmissionSelection(Arguments{}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), currentRunner, root, td, meta)
	if err != nil || !allowUpgrade || refreshed.RunnerOwnership != metarecord.RunnerOwnershipManaged || refreshed.Runner != currentRunner {
		t.Fatalf("legacy retry did not select the current managed runner: args=%+v allowUpgrade=%v err=%v", refreshed, allowUpgrade, err)
	}
	if recorded, recordErr := td.HasManagedRunnerMigration(); recordErr != nil || !recorded {
		t.Fatalf("retry did not persist managed ownership before runner replacement: recorded=%v err=%v", recorded, recordErr)
	}
	if err = os.Remove(oldRunner); err != nil {
		t.Fatal(err)
	}
	ownership, err := supervisorrunneridentity.RunnerOwnershipForTask(root, td, meta)
	if err != nil || ownership != metarecord.RunnerOwnershipManaged {
		t.Fatalf("retry ownership after old installation removal = %q err=%v", ownership, err)
	}
	requireLegacyRunnerContinuation(t, root, req)
}

func TestLegacyInspectionRetryAcceptsSelectedInstalledRunner(t *testing.T) {
	fixture, td := inspectionproof.PrepareLegacy(t, inspectionproof.Legacy{})
	currentRunner := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	execfixture.WriteExecutable(t, currentRunner, "current managed inspection runner")
	before := inspectionproof.LegacyRecords(t, fixture, td)
	selection := refreshLegacyInspectionRetry(t, fixture, td, currentRunner)
	deps := legacyInspectionRetryDependencies(fixture, currentRunner)
	for _, removeOld := range []bool{false, true} {
		if removeOld {
			if err := os.Remove(fixture.WorkerPath()); err != nil {
				t.Fatal(err)
			}
		}
		if err := admissionsubmission.ValidateManagedRetrySubmissionRunnerContext(t.Context(), submissionValidationStore(deps), td, &fixture.Request, &fixture.Meta, selection.Runner, currentRunner); err != nil {
			t.Errorf("submission rejected selected installed runner (old removed=%t): %v", removeOld, err)
		}
		profile, err := prepareMatchedProfileForRunner(deps, fixture.Store.Root, fixture.Request, fixture.Meta, fixture.Store, selection.Runner, selection.RunnerOwnership)
		if err != nil || profile.Plan.Directory != fixture.Request.CanonicalCwd {
			t.Errorf("provider preparation rejected selected installed runner (old removed=%t): profile=%+v err=%v", removeOld, profile, err)
		}
		inspectionproof.RequireLegacyRecords(t, fixture, td, before)
	}
	fixture.RequireLegacyOwnership(t)
}

func refreshLegacyInspectionRetry(t *testing.T, fixture *inspectionproof.Fixture, td *taskdir.TaskDir, currentRunner string) supervisorconfig.AdmissionSelection {
	t.Helper()
	if recorded, err := td.HasManagedRunnerMigration(); err != nil || recorded {
		t.Fatalf("fixture must start without migration: recorded=%t err=%v", recorded, err)
	}
	selection, allowUpgrade, err := supervisorretry.RefreshManagedRetryRunnerContext(t.Context(), supervisorAdmissionSelection(Arguments{}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), currentRunner, fixture.Store.Root, td, &fixture.Meta)
	if err != nil || !allowUpgrade || selection.Runner != currentRunner || selection.RunnerOwnership != metarecord.RunnerOwnershipManaged {
		t.Fatalf("legacy retry did not select installed runner: selection=%+v allowUpgrade=%t err=%v", selection, allowUpgrade, err)
	}
	if recorded, err := td.HasManagedRunnerMigration(); err != nil || !recorded {
		t.Fatalf("legacy retry did not persist migration: recorded=%t err=%v", recorded, err)
	}
	return selection
}

func legacyInspectionRetryDependencies(fixture *inspectionproof.Fixture, currentRunner string) Dependencies {
	return Dependencies{
		ResourceChecker:  resourcecheck.Clear(),
		RunnerExecutable: currentRunner,
		Environment:      os.Environ(),
		PrepareCandidate: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
			return fixture.Candidate(), nil
		},
	}
}

func TestLegacyInspectionRetryRefusesUnprovenOrCustomSuccessor(t *testing.T) {
	for _, test := range []struct {
		name string
		inspectionproof.Legacy
		unselected     bool
		wantSubmission error
		wantProvider   error
	}{
		{name: "custom task", Legacy: inspectionproof.Legacy{TaskOwnership: metarecord.RunnerOwnershipCustom}, wantSubmission: taskfault.ErrIdentityMismatch, wantProvider: task.ErrEvidenceFault},
		{name: "custom binding", Legacy: inspectionproof.Legacy{BindingOwnership: metarecord.RunnerOwnershipCustom}, wantSubmission: taskfault.ErrIdentityMismatch, wantProvider: task.ErrEvidenceFault},
		{name: "blank nonlegacy binding", Legacy: inspectionproof.Legacy{NonLegacyWorker: true}, wantSubmission: taskfault.ErrIdentityMismatch, wantProvider: task.ErrEvidenceFault},
		{name: "unselected runner", unselected: true, wantSubmission: taskfault.ErrIdentityMismatch, wantProvider: task.ErrEvidenceFault},
		{name: "failed proof", Legacy: inspectionproof.Legacy{FailedProof: true}, wantSubmission: task.ErrEvidenceFault, wantProvider: task.ErrEvidenceFault},
		{name: "missing proof", Legacy: inspectionproof.Legacy{MissingProof: true}, wantSubmission: taskfault.ErrIdentityMismatch, wantProvider: os.ErrNotExist},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture, td := inspectionproof.PrepareLegacy(t, test.Legacy)
			currentRunner := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
			execfixture.WriteExecutable(t, currentRunner, "selected installed runner")
			selectedRunner := currentRunner
			ownership := test.TaskOwnership
			if test.TaskOwnership == "" {
				selection := refreshLegacyInspectionRetry(t, fixture, td, currentRunner)
				ownership = selection.RunnerOwnership
			}
			if test.unselected {
				selectedRunner = filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "unselected-runner")
				execfixture.WriteExecutable(t, selectedRunner, "unselected runner")
			}
			before := inspectionproof.LegacyRecords(t, fixture, td)
			deps := legacyInspectionRetryDependencies(fixture, currentRunner)
			if err := admissionsubmission.ValidateManagedRetrySubmissionRunnerContext(t.Context(), submissionValidationStore(deps), td, &fixture.Request, &fixture.Meta, selectedRunner, currentRunner); !errors.Is(err, test.wantSubmission) {
				t.Errorf("submission error=%v, want %v", err, test.wantSubmission)
			}
			if _, err := prepareMatchedProfileForRunner(deps, fixture.Store.Root, fixture.Request, fixture.Meta, fixture.Store, selectedRunner, ownership); !errors.Is(err, test.wantProvider) {
				t.Errorf("provider preparation error=%v, want %v", err, test.wantProvider)
			}
			if fixture.Finalizations() != 0 || fixture.Projections() != 0 {
				t.Fatalf("refused successor crossed provider callbacks: finalize=%d project=%d", fixture.Finalizations(), fixture.Projections())
			}
			inspectionproof.RequireLegacyRecords(t, fixture, td, before)
		})
	}
}

func newLegacyRunnerTask(t *testing.T, store *taskdir.Store, runner string) (*taskdir.TaskDir, *taskspec.TaskRecord, *metarecord.MetaRecord) {
	t.Helper()
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	brief := []byte("legacy task")
	requested := taskrequest.TaskConfig{Permission: "read-only", Budget: "1m0s"}
	digest := taskdigest.ComputeSHA256([]byte("runner migration test"))
	req := &taskspec.TaskRecord{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, TaskID: strings.Repeat("e", 32),
		Provider: "fixture:test", Mode: "read-only", CanonicalCwd: cwd, RequestedConfig: requested,
		BudgetNanos: int64(time.Minute), BriefSHA256: taskdigest.ComputeSHA256(brief), BriefLength: int64(len(brief)),
	}
	meta := &metarecord.MetaRecord{
		SchemaVersion: task.SchemaVersion, RootID: store.RootID, TaskID: req.TaskID,
		RequestedConfig: requested, EffectiveConfig: effectivepolicy.EffectiveConfig{Containment: "fixture-only", Approval: "never", Digest: digest},
		Containment: "fixture-only", Approval: "never", ProviderExecutable: "/tmp/fixture-provider", ProviderVersion: "fixture-v1",
		RunnerExecutable: runner, Environment: []string{"HOME=" + supervisorfixturepaths.CanonicalTempDir(t)},
		PublisherBuild: "runner-migration-test", PublisherVersion: "runner-migration-test", Predicate: predicateref.FixturePredicateRef(),
		SupervisorConfig: supervisorref.SupervisorRef{
			ClientExecutable: "/tmp/pueue", ClientSHA256: digest, ResolvedConfigSHA256: digest,
			ConfigPath: supervisorroot.ConfigPath(store.Root), ConfigDigest: digest,
			Endpoint: "unix:" + filepath.Join(store.Root, ".supervisor", "run", "pueue.sock"), ObservedVersion: pueuefixture.FixtureVersion,
		},
		CreatedAt: time.Now().UTC().Format(time.RFC3339Nano),
	}
	td, err := store.CreateTask(req.TaskID, req, brief, meta)
	if err != nil {
		t.Fatal(err)
	}
	return td, req, meta
}

func TestAdmissionQueueRepairUsesManagedRunnerForCustomTask(t *testing.T) {
	custom := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "custom-delegate-run")
	managed := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	execfixture.WriteExecutable(t, custom, "custom runner")
	execfixture.WriteExecutable(t, managed, "managed runner")

	got, err := admissionQueueRepairRunner(Arguments{Values: commandinput.Values{Runner: custom}}, Dependencies{ResourceChecker: resourcecheck.Clear(), RunnerExecutable: managed}, custom)
	if err != nil {
		t.Fatal(err)
	}
	if got != managed {
		t.Fatalf("queue repair runner = %q, want managed runner %q", got, managed)
	}

	got, err = admissionQueueRepairRunner(Arguments{Values: commandinput.Values{Runner: custom}}, Dependencies{ResourceChecker: resourcecheck.Clear(), RunnerExecutable: filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")}, custom)
	if err != nil || got != "" {
		t.Fatalf("missing managed queue repair runner = %q, err=%v, want skipped", got, err)
	}

	got, err = admissionQueueRepairRunner(Arguments{runnerOwnership: metarecord.RunnerOwnershipManaged}, Dependencies{ResourceChecker: resourcecheck.Clear(), RunnerExecutable: custom}, managed)
	if err != nil || got != managed {
		t.Fatalf("managed task queue repair runner = %q, err=%v, want selected task runner %q", got, err, managed)
	}
}

func TestRefreshManagedRetryRunnerUsesCurrentStateRunner(t *testing.T) {
	root := supervisorfixturepaths.CanonicalTempDir(t)
	source := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run")
	execfixture.WriteExecutable(t, source, "current managed runner")
	meta := &metarecord.MetaRecord{
		RunnerExecutable: filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "delegate-run"),
		RunnerOwnership:  metarecord.RunnerOwnershipManaged,
		SupervisorConfig: supervisorref.SupervisorRef{ConfigPath: supervisorroot.ConfigPath(root)},
	}

	got, allowUpgrade, err := supervisorretry.RefreshManagedRetryRunnerContext(t.Context(), supervisorAdmissionSelection(Arguments{}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), source, root, nil, meta)
	if err != nil {
		t.Fatal(err)
	}
	if !allowUpgrade || got.RunnerOwnership != metarecord.RunnerOwnershipManaged || got.Runner != source {
		t.Fatalf("managed retry selection = %+v, allowUpgrade=%v", got, allowUpgrade)
	}
	if got.Runner != source {
		t.Fatalf("refreshed state runner %q did not verify as current managed executable", got.Runner)
	}

	meta.SupervisorConfig.ConfigPath = filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "external-pueue.yml")
	got, allowUpgrade, err = supervisorretry.RefreshManagedRetryRunnerContext(t.Context(), supervisorAdmissionSelection(Arguments{}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), source, root, nil, meta)
	if err != nil {
		t.Fatal(err)
	}
	if !allowUpgrade || got.RunnerOwnership != metarecord.RunnerOwnershipManaged || got.Runner != source {
		t.Fatalf("external-supervisor retry selection = %+v, allowUpgrade=%v", got, allowUpgrade)
	}
	if got.Runner != source {
		t.Fatalf("external-supervisor retry runner %q did not verify as current managed executable", got.Runner)
	}

	custom := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "custom-runner")
	execfixture.WriteExecutable(t, custom, "custom runner")
	meta.RunnerExecutable = custom
	meta.RunnerOwnership = metarecord.RunnerOwnershipCustom
	got, allowUpgrade, err = supervisorretry.RefreshManagedRetryRunnerContext(t.Context(), supervisorAdmissionSelection(Arguments{}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), source, root, nil, meta)
	if err != nil || allowUpgrade || got.Runner != "" {
		t.Fatalf("custom retry was rewritten: args=%+v allowUpgrade=%v err=%v", got, allowUpgrade, err)
	}
}

func TestManagedContinuationKeepsRunnerOwnership(t *testing.T) {
	root := supervisorfixturepaths.CanonicalTempDir(t)
	managedRunner := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "old-install", "delegate-run")
	execfixture.WriteExecutable(t, managedRunner, "old managed runner")
	meta := &metarecord.MetaRecord{
		Environment:      []string{"HOME=/task"},
		RunnerExecutable: managedRunner,
		RunnerOwnership:  metarecord.RunnerOwnershipManaged,
		SupervisorConfig: supervisorref.SupervisorRef{ConfigPath: filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "pueue.yml")},
	}
	arguments := Arguments{Values: commandinput.Values{Runner: managedRunner, Config: taskrequest.TaskConfig{Budget: "1m"}}}
	if err := tasksuccessorrequest.ValidateContinuationMetadata(root, supervisorAdmissionSelection(arguments, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), meta); err != nil {
		t.Fatal(err)
	}
	got, err := tasksuccessorrequest.BuildContinuationRequest(dispatchRequest(arguments, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), root, &taskspec.TaskRecord{TaskID: "continuation"}, meta, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got.Selection.Runner != "" || supervisorselection.RequestedRunnerOwnership(got.Selection) != metarecord.RunnerOwnershipManaged {
		t.Fatalf("managed continuation lost runner ownership: args=%+v", got)
	}
}
