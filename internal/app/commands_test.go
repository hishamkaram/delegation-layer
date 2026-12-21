package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/cancelqueue"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/probefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	supervisorselection "github.com/hishamkaram/delegation-layer/internal/supervisor/selection"
	supervisorsetup "github.com/hishamkaram/delegation-layer/internal/supervisor/setup"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	tasksuccessorrequest "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/successorrequest"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

func TestCollectWithoutBudgetStopDoesNotRecoverPrivateSupervisor(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	td, req := lifecyclefixture.NewAppTaskInStoreWithSupervisorConfig(t, store, strings.Repeat("d", 32), false, nil, supervisorroot.ConfigPath(store.Root))
	defer lifecyclefixture.CloseAppTestTask(t, store, td)

	result := collect(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: req.TaskID}}, storeDependencies{
		observeSupervisor: true,
		supervisorLookup:  installation.ExecutableLookup{InitialExecutable: filepath.Join(t.TempDir(), "missing-pueue")},
	})
	if result.code != 3 || result.err != nil {
		t.Fatalf("collect without budget-stop evidence tried supervisor recovery: %+v", result)
	}
	if _, err = os.Lstat(filepath.Join(store.Root, ".supervisor")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("collect without budget-stop evidence created private supervisor state: %v", err)
	}
}

func TestCancelWithoutSubmissionDoesNotRecoverPrivateSupervisor(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	td, req := lifecyclefixture.NewAppTaskInStoreWithSupervisorConfig(t, store, strings.Repeat("e", 32), false, nil, supervisorroot.ConfigPath(store.Root))
	defer lifecyclefixture.CloseAppTestTask(t, store, td)

	result := cancel(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: req.TaskID}}, Dependencies{
		InitialSupervisorExecutable: filepath.Join(t.TempDir(), "missing-pueue"),
	})
	if result.err != nil || result.code != 0 || result.response.Stop == nil || result.response.Stop.Action != "not-launched" || result.response.Stop.NumericTaskID != nil {
		t.Fatalf("cancel prepared task without supervisor recovery: %+v", result)
	}
	if _, err = os.Lstat(filepath.Join(store.Root, ".supervisor")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancel without submission acquired supervisor authority: %v", err)
	}
}

func TestCancelStopsTaskWithoutRunningOptionalQueueRepair(t *testing.T) {
	fixture := cancelqueue.New(t)
	stateRoot := fixture.Root()
	fixture.PublishReady(t)
	taskID := fixture.CreateTask(t)
	fixture.HoldMaintenance(t)

	result := cancel(Arguments{Values: commandinput.Values{Root: stateRoot, TaskID: taskID}}, Dependencies{
		SupervisorOptions: fixture.Options(), InitialSupervisorExecutable: fixture.InitialExecutable(),
	})
	if result.code != 0 || result.err != nil || result.response.Stop == nil || result.response.Stop.Action != "remove" {
		t.Fatalf("cancel did not send the saved stop request while holding a shared task lease: %+v err=%v", result, result.err)
	}
	commands, err := os.ReadFile(fixture.CommandLog())
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(commands), "remove\n"); got != 1 {
		t.Fatalf("supervisor received remove %d times, want exactly once; commands=%q", got, commands)
	}
	for _, command := range []string{"parallel", "edit", "add", "enqueue"} {
		if strings.Contains(string(commands), command+"\n") {
			t.Fatalf("cancel performed optional queue repair %s: %q", command, commands)
		}
	}
	if _, err = os.Lstat(filepath.Join(stateRoot, ".supervisor", "pueue-pair.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cancel performed optional supervisor-pair migration: %v", err)
	}
}

func TestCancelRoutesThroughActiveLifetimeOwnerWithoutKillingSupervisorJob(t *testing.T) {
	stateRoot, fixture, taskID, ownerTask := cancelqueue.WithLifetimeOwner(t)
	result := cancel(Arguments{Values: commandinput.Values{Root: stateRoot, TaskID: taskID}}, Dependencies{
		SupervisorOptions: fixture.Options(), InitialSupervisorExecutable: fixture.InitialExecutable(),
	})
	if result.code != 0 || result.err != nil || result.response.Stop == nil {
		t.Fatalf("cancel did not durably route through the lifetime owner: %+v", result)
	}
	stop := result.response.Stop
	if stop.Action != "terminate" || !stop.Requested || !stop.Attempted || !stop.InFlight || stop.Terminated {
		t.Fatalf("unexpected lifetime-owned stop response: %+v", stop)
	}
	commands, err := os.ReadFile(fixture.CommandLog())
	if err != nil {
		t.Fatal(err)
	}
	if got := string(commands); strings.Contains(got, "remove\n") || strings.Contains(got, "kill\n") {
		t.Fatalf("cancel bypassed the active lifetime owner: %q", got)
	}
	requested, err := ownerTask.UserStopRequestedContext(context.Background())
	if err != nil || !requested {
		t.Fatalf("durable user stop requested = %t, error = %v", requested, err)
	}
}

func TestDispatchExistingRejectsChangedExplicitSupervisorConfig(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, false)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	result := dispatch(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: req.TaskID, Provider: req.Provider, Cwd: req.CanonicalCwd, Config: req.RequestedConfig, BriefBytes: []byte("brief"), PueueConfig: "/tmp/other-pueue.yml"}}, Dependencies{ResourceChecker: resourcecheck.Clear()})
	if result.code != 2 || !errors.Is(result.err, task.ErrRequestConflict) {
		t.Fatalf("changed explicit config was not refused: %+v", result)
	}
	if _, err := td.ReadSubmission(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("changed explicit config mutated admission: %v", err)
	}
}

func TestDispatchExistingAcceptsMatchingExplicitSupervisorConfig(t *testing.T) {
	store, td, req := lifecyclefixture.NewAppTestTask(t, true)
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	if _, cleanupErr, collectErr := td.Collect(predicateref.FixturePredicateRef()); cleanupErr != nil || collectErr != nil {
		t.Fatalf("preparing terminal task cleanup=%v collect=%v", cleanupErr, collectErr)
	}
	result := dispatch(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: req.TaskID, Provider: req.Provider, Cwd: req.CanonicalCwd, Config: req.RequestedConfig, BriefBytes: []byte("brief"), PueueConfig: "/tmp/app-pueue.yml"}}, Dependencies{ResourceChecker: resourcecheck.Clear()})
	if result.code != 0 || result.err != nil || result.response.Publication != task.PublicationCommitted.String() {
		t.Fatalf("matching explicit config was not accepted: %+v", result)
	}
}

func TestDispatchExistingRejectsChangedRunnerBeforePrivateQueueRepair(t *testing.T) {
	store, err := taskdir.InitStore(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	td, req := lifecyclefixture.NewAppTaskInStoreWithSupervisorConfig(t, store, strings.Repeat("a", 32), false, nil, supervisorroot.ConfigPath(store.Root))
	defer lifecyclefixture.CloseAppTestTask(t, store, td)
	result := dispatch(Arguments{Values: commandinput.Values{Root: store.Root, TaskID: req.TaskID, Provider: req.Provider, Cwd: req.CanonicalCwd, Config: req.RequestedConfig, BriefBytes: []byte("brief"), Runner: filepath.Join(t.TempDir(), "other-runner")}}, Dependencies{ResourceChecker: resourcecheck.Clear()})
	if result.code != 2 || !errors.Is(result.err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("changed runner was not refused before supervisor repair: %+v", result)
	}
	if _, err = os.Lstat(filepath.Join(store.Root, ".supervisor")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("rejected runner override mutated private supervisor state: %v", err)
	}
}

func TestMergeCommandCloseMakesAllResultsOperationalFailures(t *testing.T) {
	injected := errors.New("close failed")
	for _, code := range []int{0, 2, 3, 4} {
		result := commandResult{response: controlresponse.New("test"), code: code}
		mergeCommandClose(&result, func() error { return injected })
		if result.code != 1 || !errors.Is(result.err, injected) || !strings.Contains(result.response.Error, injected.Error()) {
			t.Fatalf("close failure code=%d was not retained: %+v", code, result)
		}
	}
}

func TestMergeCommandCloseProjectsLateVerdictsAndProofsTogether(t *testing.T) {
	native := &os.PathError{Op: "open", Path: "test", Err: os.ErrPermission}
	verdict := prooferr.Classify(task.ErrEvidenceFault, native)
	for name, pair := range map[string][2]error{
		"late proof":   {verdict, prooferr.ErrUncertainDurability},
		"late verdict": {prooferr.ErrUncertainDurability, verdict},
	} {
		t.Run(name, func(t *testing.T) {
			result := failed(controlresponse.New("tasks"), pair[0], 1)
			mergeCommandClose(&result, func() error { return pair[1] })
			if result.code != 1 || !errors.Is(result.err, prooferr.ErrUncertainDurability) ||
				errors.Is(result.err, task.ErrEvidenceFault) || !errors.Is(result.err, native) {
				t.Fatalf("late fault lost its native cause or exposed an unproven verdict: %v", result.err)
			}
		})
	}
}

func TestMissingInitialSupervisorConfigUsesPrivateSupervisorPath(t *testing.T) {
	t.Setenv("DELEGATE_PUEUE_CONFIG", "")
	path, err := supervisorselection.ResolveInitialConfig(supervisorAdmissionSelection(Arguments{}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()))
	if err != nil || path != "" {
		t.Fatalf("missing initial config was not left for private supervisor resolution: path=%q err=%v", path, err)
	}
}

func TestExplicitSupervisorConfigCannotClaimPrivateStatePath(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	_, err := supervisorsetup.BindInitialWithStart(supervisorAdmissionSelection(Arguments{Values: commandinput.Values{PueueConfig: supervisorroot.ConfigPath(root)}}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), supervisorAdmissionOptions(Dependencies{ResourceChecker: resourcecheck.Clear()}, pueue.Options{}), root, true)
	if !errors.Is(err, queueprotocol.ErrConfiguration) {
		t.Fatalf("private state config was accepted as an explicit supervisor: %v", err)
	}
}

func TestLegacyPrivateBindingWithoutDaemonIdentityRequiresResolvedPair(t *testing.T) {
	store, _, _ := newColdSupervisorProbeTestFixture(t)
	root := store.Root
	bin := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	initialExecutable := filepath.Join(bin, "delegate")
	execfixture.WriteExecutable(t, initialExecutable, "#!/bin/sh\nexit 0\n")
	digest := taskdigest.ComputeSHA256([]byte("legacy supervisor"))
	saved := supervisorref.SupervisorRef{
		ClientExecutable:     "/tmp/pueue",
		ClientSHA256:         digest,
		ResolvedConfigSHA256: digest,
		Endpoint:             "unix:/tmp/pueue.sock",
		ConfigPath:           supervisorroot.ConfigPath(root),
		ConfigDigest:         digest,
		ObservedVersion:      "legacy-pueue",
	}
	if _, err := supervisorbinding.RecoverPrivateClient(t.Context(), store, saved, pueue.Options{}, installation.ExecutableLookup{InitialExecutable: initialExecutable}); !errors.Is(err, queueprotocol.ErrBinding) {
		t.Fatalf("legacy private binding without a resolvable executable pair was accepted: %v", err)
	}
}

func TestPartialPrivateDaemonIdentityIsRejected(t *testing.T) {
	store, _, _ := newColdSupervisorProbeTestFixture(t)
	root := store.Root
	digest := taskdigest.ComputeSHA256([]byte("legacy supervisor"))
	saved := supervisorref.SupervisorRef{
		ClientExecutable: "/tmp/pueue", ClientSHA256: digest,
		DaemonExecutable: "/tmp/pueued", ResolvedConfigSHA256: digest,
		Endpoint: "unix:/tmp/pueue.sock", ConfigPath: supervisorroot.ConfigPath(root),
		ConfigDigest: digest, ObservedVersion: "legacy-pueue",
	}
	if _, err := supervisorbinding.RecoverPrivateClient(t.Context(), store, saved, pueue.Options{}, installation.ExecutableLookup{}); !errors.Is(err, queueprotocol.ErrBinding) {
		t.Fatalf("partial private daemon identity was accepted: %v", err)
	}
}

func TestPrivateRecoveryResolvesPairBesideActiveExecutable(t *testing.T) {
	store, _, _ := newColdSupervisorProbeTestFixture(t)
	root := store.Root
	bin := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	activeExecutable := filepath.Join(bin, "delegate")
	digest := taskdigest.ComputeSHA256([]byte("private supervisor"))
	for _, path := range []string{activeExecutable, filepath.Join(bin, "pueue"), filepath.Join(bin, "pueued")} {
		if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	oldInstall := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "removed-install")
	saved := supervisorref.SupervisorRef{
		ClientExecutable:     filepath.Join(oldInstall, "pueue"),
		ClientSHA256:         digest,
		DaemonExecutable:     filepath.Join(oldInstall, "pueued"),
		DaemonSHA256:         digest,
		ResolvedConfigSHA256: digest,
		Endpoint:             "unix:" + filepath.Join(root, ".supervisor", "runtime", "pueue.sock"),
		ConfigPath:           supervisorroot.ConfigPath(root),
		ConfigDigest:         digest,
		ObservedVersion:      "pueue 4.0.4",
	}
	emptyPath := supervisorfixturepaths.CanonicalTempDir(t)
	t.Setenv("PATH", emptyPath)
	_, err := supervisorbinding.RecoverPrivateClient(t.Context(), store, saved, pueue.Options{}, installation.ExecutableLookup{InitialExecutable: activeExecutable})
	if err == nil || !strings.Contains(err.Error(), "saved private supervisor config is unavailable") {
		t.Fatalf("recovery did not resolve the active executable pair before validating saved state: %v", err)
	}
}

func TestSupervisorOptionsSnapshotPreservesCurrentControlEnvironment(t *testing.T) {
	t.Setenv("HOME", filepath.Join(t.TempDir(), "home"))
	if runtime.GOOS == "linux" {
		t.Setenv("XDG_RUNTIME_DIR", filepath.Join(t.TempDir(), "runtime"))
	}
	options := Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment().supervisorControlScope()
	if options.Environment == nil || !strings.Contains(strings.Join(options.Environment, "\x00"), "HOME=") {
		t.Fatalf("current supervisor environment was not captured: %v", options.Environment)
	}
	if runtime.GOOS == "linux" && !strings.Contains(strings.Join(options.Environment, "\x00"), "XDG_RUNTIME_DIR=") {
		t.Fatalf("Linux XDG runtime selector was not captured: %v", options.Environment)
	}
}

func TestContinuationMetadataRequiresRecordedLaunchState(t *testing.T) {
	root := filepath.Clean(t.TempDir())
	meta := &metarecord.MetaRecord{SupervisorConfig: supervisorref.SupervisorRef{ConfigPath: filepath.Join(t.TempDir(), "pueue.yml")}}
	if err := tasksuccessorrequest.ValidateContinuationMetadata(root, supervisorAdmissionSelection(Arguments{}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), meta); err == nil || !strings.Contains(err.Error(), "launch environment") {
		t.Fatalf("missing launch environment was accepted: %v", err)
	}
	meta.Environment = []string{"HOME=/task"}
	if err := tasksuccessorrequest.ValidateContinuationMetadata(root, supervisorAdmissionSelection(Arguments{}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), meta); err == nil || !strings.Contains(err.Error(), "runner executable") {
		t.Fatalf("missing runner was accepted: %v", err)
	}
	meta.RunnerExecutable = "/task/runner"
	if err := tasksuccessorrequest.ValidateContinuationMetadata(root, supervisorAdmissionSelection(Arguments{Values: commandinput.Values{Runner: "/other/runner"}}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), meta); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("runner override error=%v", err)
	}
	if err := tasksuccessorrequest.ValidateContinuationMetadata(root, supervisorAdmissionSelection(Arguments{Values: commandinput.Values{PueueConfig: "/other/pueue.yml"}}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), meta); !errors.Is(err, task.ErrRequestConflict) {
		t.Fatalf("supervisor override error=%v", err)
	}
	if err := tasksuccessorrequest.ValidateContinuationMetadata(root, supervisorAdmissionSelection(Arguments{Values: commandinput.Values{Runner: meta.RunnerExecutable, PueueConfig: meta.SupervisorConfig.ConfigPath}}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), meta); err != nil {
		t.Fatalf("matching continuation metadata rejected: %v", err)
	}
}

func TestBuildContinuationArgumentsPinsResolvedRoot(t *testing.T) {
	root := filepath.Clean(t.TempDir())
	savedSupervisor := supervisorref.SupervisorRef{
		ClientExecutable:     "/task/pueue",
		ClientSHA256:         strings.Repeat("a", 64),
		ResolvedConfigSHA256: strings.Repeat("b", 64),
		Endpoint:             "unix:/task/pueue.sock",
		ConfigPath:           "/task/pueue.yml",
		ConfigDigest:         strings.Repeat("c", 64),
		ObservedVersion:      "task-pueue",
	}
	predecessor := &taskspec.TaskRecord{
		TaskID:       strings.Repeat("a", 32),
		Provider:     config.ProviderFixture,
		CanonicalCwd: "/workspace",
		RequestedConfig: taskrequest.TaskConfig{
			Permission: config.ModeReadOnly,
			Budget:     "1m",
		},
	}
	meta := &metarecord.MetaRecord{Environment: []string{"HOME=/task"}, RunnerExecutable: "/task/runner", RunnerOwnership: metarecord.RunnerOwnershipManaged, SupervisorConfig: savedSupervisor}
	arguments, err := tasksuccessorrequest.BuildContinuationRequest(dispatchRequest(Arguments{Values: commandinput.Values{Config: taskrequest.TaskConfig{Budget: "1m"}}}, Dependencies{ResourceChecker: resourcecheck.Clear()}.withCapturedEnvironment()), root, predecessor, meta, []byte("brief"))
	if err != nil {
		t.Fatal(err)
	}
	if arguments.Root != root {
		t.Fatalf("continuation root=%q, want resolved predecessor root %q", arguments.Root, root)
	}
	if arguments.Selection.SavedSupervisor == nil || *arguments.Selection.SavedSupervisor != savedSupervisor {
		t.Fatalf("continuation supervisor binding=%+v, want %+v", arguments.Selection.SavedSupervisor, savedSupervisor)
	}
}

func TestContinuationAdmissionUsesSavedSupervisorBinding(t *testing.T) {
	root := filepath.Join(t.TempDir(), "state")
	savedClient, options, _, _ := newOrdinarySubmissionReceiptSupervisor(t)
	t.Cleanup(func() {
		if closeErr := savedClient.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	saved := savedClient.Binding()
	deps := Dependencies{ResourceChecker: resourcecheck.Clear(), InitialSupervisorExecutable: filepath.Join(t.TempDir(), "unavailable-pueue")}.withCapturedEnvironment()
	client, err := supervisorsetup.BindInitialWithStart(supervisorAdmissionSelection(Arguments{savedSupervisor: &saved}, deps), supervisorAdmissionOptions(deps, options), root, true)
	probefixture.SettleSupervisorProbeTestClient(t, client, err)
	if err != nil {
		t.Fatal(err)
	}
	if got := client.Binding(); got != saved {
		t.Fatalf("continuation rebound supervisor: got=%+v want=%+v", got, saved)
	}
}
