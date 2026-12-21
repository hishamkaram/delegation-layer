package app

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/probefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/callbackrecovery"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/fixtureturn"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/grouprecovery"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalcommand"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalpair"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalstate"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicaltask"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/queuedrepair"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/runnerqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulingfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	supervisorclient "github.com/hishamkaram/delegation-layer/internal/supervisor/client"
	supervisorcontinuation "github.com/hishamkaram/delegation-layer/internal/supervisor/continuation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	tasksubmit "github.com/hishamkaram/delegation-layer/internal/task/submitrecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorreceipt"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	tasktaskmeta "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/taskmeta"
	"github.com/hishamkaram/delegation-layer/internal/testutil/resourcecheck"
)

type historicalSupervisorFixture struct {
	component         *componentfixture.Owner
	root              string
	store             *taskdir.Store
	td                *taskdir.TaskDir
	req               taskspec.TaskRecord
	meta              metarecord.MetaRecord
	submit            tasksubmit.SubmitRecord
	receipt           supervisorreceipt.SupervisorReceipt
	predecessor       supervisorref.SupervisorRef
	predecessorClient *pueue.Client
	successor         supervisorref.SupervisorRef
	current           *pueue.Client
	clientA           string
	daemonA           string
	clientB           string
	daemonB           string
	provider          string
	runner            string
	statusPath        string
	commandLog        string
	daemonStartLog    string
	readyPath         string
	options           pueue.Options
	controlOwner      string
}

func (f *historicalSupervisorFixture) evidence() historicaltask.Evidence {
	return historicaltask.Evidence{Request: f.req, Meta: f.meta, Submit: f.submit, Receipt: f.receipt, Predecessor: f.predecessor}
}

func (f *historicalSupervisorFixture) transition() historicalstate.Transition {
	return historicalstate.Transition{Root: f.root, Predecessor: f.predecessor, Successor: f.successor}
}

func (f *historicalSupervisorFixture) pairFiles() historicalpair.Files {
	return historicalpair.Files{
		Directory: f.component.Base(), Root: f.root, Ready: f.readyPath, Status: f.statusPath, Commands: f.commandLog, Starts: f.daemonStartLog,
	}
}

func (f *historicalSupervisorFixture) replacement() callbackrecovery.Replacement {
	return callbackrecovery.Replacement{Files: f.pairFiles(), Predecessor: f.predecessor, Client: f.clientB, Daemon: f.daemonB}
}

func (f *historicalSupervisorFixture) queuedPredecessor() queuedrepair.Predecessor {
	return queuedrepair.Predecessor{Files: f.pairFiles(), Transition: f.transition(), Provider: f.provider, Runner: f.runner, Client: f.clientB, Cwd: f.req.CanonicalCwd}
}

type historicalSupervisorOperation struct {
	name       string
	wantAction string
	run        func(*testing.T, *historicalSupervisorFixture) (int, []byte, []byte)
}

func TestHistoricalSupervisorRecoveryUsesCompletedSuccessor(t *testing.T) {
	t.Parallel()
	for _, operation := range historicalSupervisorOperations() {
		for _, stopped := range []bool{false, true} {
			runHistoricalSupervisorScenario(t, operation, stopped)
		}
	}
}

func historicalSupervisorOperations() []historicalSupervisorOperation {
	return []historicalSupervisorOperation{
		{name: "status-reconciliation", run: runHistoricalStatusReconciliation},
		{name: "cancel-stop", wantAction: "kill", run: runHistoricalCancelStop},
		{name: "runner-reconciliation", run: runHistoricalRunnerReconciliation},
	}
}

func runHistoricalSupervisorScenario(t *testing.T, operation historicalSupervisorOperation, stopped bool) {
	t.Helper()
	t.Run(operation.name+"/"+historicalSupervisorStateName(stopped), func(t *testing.T) {
		t.Parallel()
		fixture := newHistoricalSupervisorFixture(t, stopped)
		var queued queuedrepair.Row
		if operation.name == "status-reconciliation" {
			queued = fixture.queuedPredecessor().Prepare(t, fixture.component, fixture.store)
		}
		code, _, _ := operation.run(t, fixture)
		assertHistoricalSupervisorOperation(t, fixture, operation, code, stopped)
		if operation.name == "status-reconciliation" {
			assertHistoricalQueuedRepair(t, fixture, queued, stopped)
		}
	})
}

func historicalSupervisorStateName(stopped bool) string {
	if stopped {
		return "stopped"
	}
	return "live"
}

func assertHistoricalSupervisorOperation(t *testing.T, fixture *historicalSupervisorFixture, operation historicalSupervisorOperation, code int, stopped bool) {
	t.Helper()
	if operation.wantAction == "" && code != 0 {
		t.Fatalf("historical %s returned exit code %d", operation.name, code)
	}
	historicalcommand.RequireSuccessor(t, fixture.pairFiles(), operation.wantAction, stopped)
	fixture.evidence().Require(t, fixture.td)
	fixture.transition().RequireRecovered(t)
}

func runHistoricalStatusReconciliation(t *testing.T, fixture *historicalSupervisorFixture) (int, []byte, []byte) {
	deps := withSupervisorProbeRouting(t, fixture.dependencies(), fixture.component)
	code, stdout, stderr, response := runHistoricalSupervisorCommandWithDependencies(t, []string{"status", fixture.req.TaskID, "--root", fixture.root, "--json"}, deps)
	if response.Admission != task.AdmissionAdmitted.String() || response.Liveness != task.LivenessRunning.String() || !historicalcommand.Matches(response.Supervisor, 7) {
		t.Fatalf("status lost the historical admission: %+v", response)
	}
	return code, stdout, stderr
}

func runHistoricalCancelStop(t *testing.T, fixture *historicalSupervisorFixture) (int, []byte, []byte) {
	deps := withSupervisorProbeRouting(t, fixture.dependencies(), fixture.component)
	code, stdout, stderr, response := runHistoricalSupervisorCommandWithDependencies(t, []string{"cancel", fixture.req.TaskID, "--root", fixture.root, "--json"}, deps)
	if response.Stop == nil || !response.Stop.Matched || !response.Stop.Attempted || response.Stop.Action != "kill" || response.Stop.Acknowledged == nil || !*response.Stop.Acknowledged || response.Stop.NumericTaskID == nil || *response.Stop.NumericTaskID != 7 {
		t.Fatalf("cancel did not control the historical queue row: %+v", response)
	}
	return code, stdout, stderr
}

func runHistoricalSupervisorCommand(t *testing.T, fixture *historicalSupervisorFixture, args []string) (int, []byte, []byte, controlresponse.Envelope) {
	t.Helper()
	return runHistoricalSupervisorCommandWithDependencies(t, args, fixture.dependencies())
}

func runHistoricalSupervisorCommandWithDependencies(t *testing.T, args []string, deps Dependencies) (int, []byte, []byte, controlresponse.Envelope) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(args, &stdout, &stderr, deps)
	stdoutBytes := append([]byte(nil), stdout.Bytes()...)
	stderrBytes := append([]byte(nil), stderr.Bytes()...)
	return code, stdoutBytes, stderrBytes, historicalcommand.Decode(t, stdoutBytes, stderrBytes, code)
}

func runHistoricalRunnerReconciliation(t *testing.T, fixture *historicalSupervisorFixture) (int, []byte, []byte) {
	deps := withSupervisorProbeRouting(t, fixture.dependencies(), fixture.component)
	deps.PrepareProfile = func(request taskspec.TaskRecord) (PreparedProfile, error) {
		return fixtureturn.ExecutionProfile(&request, fixture.provider, nil), nil
	}
	deps.ExecutionHooks = execution.Hooks{Start: func(*exec.Cmd) error {
		return errors.New("historical supervisor provider start guard")
	}}
	var stdout, stderr bytes.Buffer
	code := RunRunner([]string{"--root", fixture.root, "--json", fixture.req.TaskID}, &stdout, &stderr, deps)
	stdoutBytes := append([]byte(nil), stdout.Bytes()...)
	stderrBytes := append([]byte(nil), stderr.Bytes()...)
	response := historicalcommand.Decode(t, stdoutBytes, stderrBytes, code)
	if response.Admission != task.AdmissionAdmitted.String() || response.Liveness != task.LivenessRunning.String() || !historicalcommand.Matches(response.Supervisor, 7) || response.Outcome == nil || response.Publication != task.PublicationRejected.String() {
		t.Fatalf("runner did not reconcile the historical queue row before its provider boundary: exit=%d response=%+v", code, response)
	}
	return code, stdoutBytes, stderrBytes
}

func TestHistoricalSupervisorRecoveryRejectsUnrelatedBinding(t *testing.T) {
	t.Parallel()
	fixture := newHistoricalSupervisorFixture(t, false)
	unrelated := fixture.predecessor
	unrelated.Endpoint = "unix:" + filepath.Join(fixture.root, ".supervisor", "run", "unrelated.sock")

	client, err := supervisorbinding.RecoverPrivateClient(t.Context(), fixture.store, unrelated, fixture.options, installation.ExecutableLookup{InitialExecutable: fixture.clientB})
	if client != nil {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
		t.Fatal("unrelated historical supervisor binding was accepted")
	}
	if err == nil || (!errors.Is(err, queueprotocol.ErrBinding) && !errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired)) {
		t.Fatalf("unrelated historical supervisor binding error = %v, want a fail-closed binding refusal", err)
	}
	if matched, matchErr := generationhistory.Matches(fixture.root, unrelated); matchErr != nil || matched {
		t.Fatalf("unrelated historical binding matched completed state: matched=%t err=%v", matched, matchErr)
	}
	fixture.transition().RequireRecovered(t)
}

func TestCompletedPrivateMigrationRecoversPendingInspectionEdgeWithoutGenerationDemotion(t *testing.T) {
	t.Parallel()
	scenario := newHistoricalInspectionMigrationScenario(t)
	fixture := scenario.fixture
	// Model the read-side coordination that ordinary bootstrap establishes,
	// before planting the interrupted inspection edge. Do not reconcile it here.
	if err := pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(context.Context) error {
		return pueue.EnsurePrivateTaskObservationWithBootstrapLock(fixture.root)
	}); err != nil {
		t.Fatal(err)
	}
	recovery := prepareHistoricalInspectionRecovery(t, scenario)
	deps := fixture.dependencies()
	probefixture.ListenSupervisorProbeTestEndpoint(t, fixture.successor.Endpoint)
	if ready, err := pueue.PrivateTaskObservationReady(fixture.root); err != nil || !ready {
		t.Fatalf("completed successor lacks ordinary task observation: ready=%t err=%v", ready, err)
	}
	if recorded, err := supervisorscheduling.OrdinarySchedulingRecorded(fixture.root, fixture.successor); err != nil || !recorded {
		t.Fatalf("completed successor lacks runtime scheduling: recorded=%t err=%v", recorded, err)
	}
	groupMigrationPath := filepath.Join(fixture.root, "inspection-group", "migration.json")
	groupMigrationBefore := testfile.Read(t, groupMigrationPath)
	rebound := assertHistoricalInspectionRecoverySelectsSuccessor(t, scenario, deps)
	if !bytes.Equal(groupMigrationBefore, testfile.Read(t, groupMigrationPath)) {
		t.Fatal("passive successor status changed the pending inspection edge")
	}
	if complete, err := inspectiongroup.GroupMigrationComplete(t.Context(), fixture.store, scenario.legacyGroup, scenario.successorGroup); err != nil || complete {
		t.Fatalf("passive successor status completed the inspection edge: complete=%t err=%v", complete, err)
	}

	admitted, err := preparePrivateAdmissionSupervisor(deps, fixture.store, deps.SupervisorOptions)
	if err != nil {
		supervisorclient.CloseMaintenance(admitted, err)
		t.Fatalf("fresh admission did not select completed successor B: %v", err)
	}
	defer supervisorclient.CloseMaintenance(admitted, nil)
	if admitted.Binding() != fixture.successor {
		t.Fatalf("fresh admission selected %+v, want successor B %+v", admitted.Binding(), fixture.successor)
	}

	completeHistoricalInspectionRecovery(t, scenario, rebound, deps)
	recovery.RequireRestored(t, fixture.store, admitted, scenario.successorGroup, fixture.pairFiles(), fixture.transition())
}

func prepareHistoricalInspectionRecovery(t *testing.T, scenario *historicalInspectionMigrationScenario) grouprecovery.Observation {
	t.Helper()
	fixture := scenario.fixture
	legacyGroup := scenario.legacyGroup
	successorGroup := scenario.successorGroup
	beforeWaits := len(fixture.component.DaemonWaits())
	// This is the crash point: private A→B is complete, while the exact group
	// edge is durable but CompleteGroupMigration has not run.
	err := pueue.WithBootstrapLock(t.Context(), fixture.root, func() error {
		if prepareErr := inspectiongroup.PrepareGroupMigration(t.Context(), fixture.store, legacyGroup, successorGroup); prepareErr != nil {
			return prepareErr
		}
		published, found, readErr := bindingrecord.Read(fixture.root)
		if readErr != nil || !found || published != fixture.predecessor {
			return errors.Join(queueprotocol.ErrBinding, readErr)
		}
		return fixture.current.MigratePrivateSupervisorWithLock(t.Context(), fixture.root)
	})
	fixture.component.OwnDaemonClients(fixture.current, beforeWaits)
	if err != nil {
		t.Fatal(err)
	}
	if complete, completeErr := generationhistory.Complete(fixture.root, fixture.successor); completeErr != nil || !complete {
		t.Fatalf("fault fixture did not complete private A→B: complete=%t err=%v", complete, completeErr)
	}
	runnerqueue.Running(t, fixture.statusPath, fixture.req.RootID, fixture.req.TaskID, 7)
	if err = os.RemoveAll(scenario.legacyDir); err != nil {
		t.Fatal(err)
	}
	if err = schedulingfixture.Write(fixture.root, fixture.successor, pueue.StagedLaunchCapability{AddStashed: true, EnqueueByID: true}); err != nil {
		t.Fatal(err)
	}

	return grouprecovery.Observe(t, fixture.pairFiles(), &fixture.options, successorGroup.Name)
}

func assertHistoricalInspectionRecoverySelectsSuccessor(t *testing.T, scenario *historicalInspectionMigrationScenario, deps Dependencies) supervisorref.SupervisorRef {
	t.Helper()
	fixture := scenario.fixture
	rebound, err := supervisorcontinuation.RebindContinuation(t.Context(), fixture.root, fixture.predecessor, continuationSupervisorOptions(deps))
	if err != nil || rebound != fixture.successor {
		t.Fatalf("continuation rebind selected %+v, want successor B %+v: %v", rebound, fixture.successor, err)
	}
	status := supervisorCommand(Arguments{Values: commandinput.Values{Root: fixture.root, SupervisorOptions: commandinput.SupervisorOptions{SupervisorAction: "status"}}}, deps)
	control := status.response.SupervisorControl
	if status.code != 0 || status.err != nil || control == nil {
		t.Fatalf("supervisor status could not observe pending inspection routing: code=%d err=%v response=%+v", status.code, status.err, control)
	}
	if control.State != "legacy_present" || control.LegacyReachability != "ready" || control.ActiveWork != "present" || control.MigrationReadiness != "blocked" || control.NextAction != "wait_for_legacy_work" || control.MigrationPhase != "" {
		t.Fatalf("pending inspection routing lost the running predecessor blocker: %+v", control)
	}
	want := supervisormaintenance.MaintenanceBlocker{Kind: "queue", TaskID: fixture.req.TaskID, QueueState: queueprotocol.StateRunning, ReasonCode: "queue_work_present", NextAction: "wait_for_legacy_work"}
	if control.FirstBlocker == nil || *control.FirstBlocker != want {
		t.Fatalf("pending inspection routing changed its exact task queue blocker: got=%+v want=%+v", control.FirstBlocker, want)
	}
	return rebound
}

func completeHistoricalInspectionRecovery(t *testing.T, scenario *historicalInspectionMigrationScenario, rebound supervisorref.SupervisorRef, deps Dependencies) {
	t.Helper()
	fixture := scenario.fixture
	var revalidated supervisorref.SupervisorRef
	err := pueue.WithBootstrapLock(t.Context(), fixture.root, func() error {
		var revalidateErr error
		revalidated, revalidateErr = supervisorcontinuation.RevalidateContinuationSuccessor(t.Context(), fixture.root, rebound, func(ctx context.Context, root string) (*taskdir.Store, error) {
			return openStoreContext(ctx, root, deps.storeDependencies(), false)
		})
		return revalidateErr
	})
	if err != nil || revalidated != fixture.successor {
		t.Fatalf("continuation revalidation selected %+v, want successor B %+v: %v", revalidated, fixture.successor, err)
	}
	if complete, completeErr := inspectiongroup.GroupMigrationComplete(t.Context(), fixture.store, scenario.legacyGroup, scenario.successorGroup); completeErr != nil || !complete {
		t.Fatalf("exclusive recovery did not complete exact A→B group edge: complete=%t err=%v", complete, completeErr)
	}
}

func TestHistoricalCancelRecoversBeforeMutationWhenSavedEndpointStopped(t *testing.T) {
	t.Parallel()
	fixture := newHistoricalSupervisorFixture(t, true)
	fixture.pairFiles().Install(t, "A", fixture.clientA, fixture.daemonA)
	testfile.Write(t, fixture.commandLog, nil)

	code, _, _ := runHistoricalCancelStop(t, fixture)
	if code != 0 {
		t.Fatalf("cancel returned exit code %d", code)
	}
	commands, err := os.ReadFile(fixture.commandLog)
	if err != nil {
		t.Fatal(err)
	}
	log := string(commands)
	if strings.Contains(log, "A ") {
		t.Fatalf("cancel contacted predecessor A after successor publication: %q", log)
	}
	if got := strings.Count(log, "B kill\n"); got != 1 {
		t.Fatalf("cancel sent successor mutation %d times, want exactly once: %q", got, log)
	}
	fixture.evidence().Require(t, fixture.td)
	fixture.transition().RequireRecovered(t)
}

func newHistoricalSupervisorFixture(t *testing.T, stopped bool) *historicalSupervisorFixture {
	t.Helper()
	fixture := newHistoricalSupervisorFixturePaths(t)
	workspace, legacyDir := prepareHistoricalSupervisorExecutables(t, fixture)
	fixture.options = historicalpair.Options()
	prepareHistoricalSupervisorTask(t, fixture, workspace)
	completeHistoricalSupervisorFixtureMigration(t, fixture, legacyDir, stopped)
	testfile.Write(t, fixture.commandLog, nil)
	return fixture
}

func newHistoricalSupervisorFixturePaths(t *testing.T) *historicalSupervisorFixture {
	t.Helper()
	owner := componentfixture.New(t, componentfixture.Persistent)
	base := owner.Base()
	return &historicalSupervisorFixture{
		component:      owner,
		root:           owner.Root(),
		controlOwner:   applaunch.Executable(t),
		statusPath:     filepath.Join(base, "status.json"),
		commandLog:     filepath.Join(base, "commands.log"),
		daemonStartLog: filepath.Join(base, "daemon-starts.log"),
		readyPath:      filepath.Join(base, "private-ready"),
		provider:       filepath.Join(base, "provider"),
		runner:         filepath.Join(base, "runner"),
	}
}

func prepareHistoricalSupervisorExecutables(t *testing.T, fixture *historicalSupervisorFixture) (string, string) {
	t.Helper()
	base := filepath.Dir(fixture.root)
	if err := os.WriteFile(fixture.commandLog, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fixture.daemonStartLog, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	execfixture.WriteExecutable(t, fixture.provider, "#!/bin/sh\nexit 0\n")
	execfixture.WriteExecutable(t, fixture.runner, "#!/bin/sh\nexit 0\n")
	workspace := filepath.Join(base, "workspace")
	if err := os.MkdirAll(workspace, 0o700); err != nil {
		t.Fatal(err)
	}
	workspace, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatal(err)
	}

	legacyDir := filepath.Join(base, "legacy")
	successorDir := filepath.Join(base, "successor")
	fixture.clientA = filepath.Join(legacyDir, "pueue")
	fixture.daemonA = filepath.Join(legacyDir, "pueued")
	fixture.clientB = filepath.Join(successorDir, "pueue")
	fixture.daemonB = filepath.Join(successorDir, "pueued")
	files := fixture.pairFiles()
	files.Install(t, "A", fixture.clientA, fixture.daemonA)
	files.Install(t, "B", fixture.clientB, fixture.daemonB)
	return workspace, legacyDir
}

func bindHistoricalSupervisorFixture(t *testing.T, fixture *historicalSupervisorFixture) {
	t.Helper()
	store, err := taskdir.InitStore(fixture.root)
	fixture.component.OwnStore(t, store)
	if err != nil {
		t.Fatal(err)
	}
	fixture.store = store
	// Retain this exact root's publication owner for later prepared journals.
	// Start remains confined to component.bindPrivate's scoped options.
	fixture.options.PrivateGenerationGuard = fixture.component
	fixture.options.WaitForPendingClose = true
	// Preserve the owned namespace in failure output before the first Start.
	t.Logf("historical supervisor fixture root=%s", fixture.root)
	legacy, err := fixture.component.BindPrivate(t.Context(), fixture.clientA, fixture.daemonA, fixture.options)
	fixture.current, fixture.predecessorClient = legacy, legacy
	if err != nil {
		t.Fatalf("bind predecessor supervisor: %v", err)
	}
	fixture.predecessor = legacy.Binding()
	// Complete staged-task fixtures need the existing runtime capability
	// receipt before observation snapshots and prepared-migration fences.
	control, cancelControl := supervisortimeout.ControlContextWithParent(t.Context(), fixture.options)
	defer cancelControl()
	if err = supervisorscheduling.EnsureAdmissionSchedulingContext(control, fixture.root, legacy); err != nil {
		t.Fatal(err)
	}
}

func prepareHistoricalSupervisorTask(t *testing.T, fixture *historicalSupervisorFixture, workspace string) {
	t.Helper()
	bindHistoricalSupervisorFixture(t, fixture)
	store := fixture.store
	brief := []byte("historical supervisor recovery")
	request := historicaltask.Record(store.RootID, workspace, brief)
	profile := fixtureturn.ExecutionProfile(&request, fixture.provider, nil)
	meta := tasktaskmeta.NewMeta(request, profile, fixture.predecessor, fixture.runner, metarecord.RunnerOwnershipCustom, "historical-supervisor-test")
	td, err := store.CreateTask(request.TaskID, &request, brief, &meta)
	fixture.td = td
	fixture.component.OwnTask(fixture.td)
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

func recordHistoricalSupervisorAdmission(t *testing.T, fixture *historicalSupervisorFixture) {
	t.Helper()
	permit, err := fixture.td.PrepareSubmission(fixture.predecessor)
	if err != nil {
		t.Fatal(err)
	}
	fixture.submit, err = historicaltask.Consume(permit)
	if err != nil {
		t.Fatal(err)
	}
	numericTaskID := int64(7)
	observation := queueobservation.Observation{
		Matched: true,
		State:   queueprotocol.StateRunning,
		Identity: queueprotocol.Identity{
			RootID:        fixture.req.RootID,
			TaskID:        fixture.req.TaskID,
			SpecSHA256:    fixture.submit.SpecSHA256,
			MetaSHA256:    fixture.submit.MetaSHA256,
			NumericTaskID: &numericTaskID,
		},
		Binding:       fixture.predecessor,
		NumericTaskID: numericTaskID,
	}
	receipt, err := observation.Receipt()
	if err != nil {
		t.Fatal(err)
	}
	if err = fixture.td.RecordSupervisorReceipt(*receipt); err != nil {
		t.Fatal(err)
	}
	fixture.receipt = *receipt
}

func completeHistoricalSupervisorFixtureMigration(t *testing.T, fixture *historicalSupervisorFixture, legacyDir string, stopped bool) {
	t.Helper()
	previous := fixture.component.DaemonWaits()
	ctx, cancel := supervisortimeout.ControlContextWithParent(t.Context(), fixture.options)
	defer cancel()
	var successor *pueue.Client
	err := pueue.WithBootstrapLockContext(ctx, fixture.root, func(locked context.Context) error {
		var prepareErr error
		successor, prepareErr = pueue.PreparePrivateForMigrationWithLock(locked, fixture.clientB, fixture.daemonB, fixture.root, fixture.component.SetupOptions(fixture.options))
		fixture.current = successor
		fixture.component.OwnClient(successor, prepareErr)
		if prepareErr != nil {
			return prepareErr
		}
		fixture.successor = successor.Binding()
		migrationErr := successor.MigratePrivateSupervisorWithLock(locked, fixture.root)
		fixture.component.OwnClient(successor, migrationErr)
		return migrationErr
	})
	fixture.component.OwnDaemonClients(successor, len(previous))
	if err != nil {
		t.Fatalf("complete explicit predecessor-to-successor migration: %v", err)
	}
	if err = componentfixture.Await(ctx, previous); err != nil {
		t.Fatal(err)
	}
	runnerqueue.Running(t, fixture.statusPath, fixture.req.RootID, fixture.req.TaskID, 7)
	if err = os.RemoveAll(legacyDir); err != nil {
		t.Fatal(err)
	}
	if stopped {
		stopHistoricalSupervisorFixture(t, fixture)
	}
}

func stopHistoricalSupervisorFixture(t *testing.T, fixture *historicalSupervisorFixture) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), pueue.PrivateControlTimeout(fixture.options))
	if err := fixture.current.Shutdown(ctx); err != nil {
		cancel()
		t.Fatalf("stop successor fixture: %v", err)
	}
	if err := fixture.current.WaitUnavailable(ctx); err != nil {
		cancel()
		t.Fatalf("drain stopped successor fixture: %v", err)
	}
	cancel()
}

func (f *historicalSupervisorFixture) dependencies() Dependencies {
	// The task's custom runner is separate from the installed control owner.
	// Keep the original daemon client's cleanup options scoped to its creator.
	options := f.options
	options.DaemonStartGuard = nil
	options.DaemonWaitOwner = nil
	options.PrivateGenerationGuard = nil
	options.ControlOwnerExecutable = f.controlOwner
	return Dependencies{
		ResourceChecker:             resourcecheck.Clear(),
		PredicateRegistry:           predicate.Default,
		SupervisorOptions:           options,
		InitialSupervisorExecutable: f.clientB,
		RunnerExecutable:            f.runner,
	}
}

func TestHistoricalSupervisorDependenciesExcludeSetupAuthority(t *testing.T) {
	owner := &componentfixture.Owner{}
	fixture := historicalSupervisorFixture{
		runner:       "/custom/task-runner",
		controlOwner: "/installed/control-owner",
		options: pueue.Options{
			DaemonStartGuard: owner, DaemonWaitOwner: owner, PrivateGenerationGuard: owner,
		},
	}
	deps := fixture.dependencies()
	if deps.SupervisorOptions.DaemonStartGuard != nil || deps.SupervisorOptions.DaemonWaitOwner != nil || deps.SupervisorOptions.PrivateGenerationGuard != nil || deps.ownerRouting != nil {
		t.Fatal("historical setup authority escaped into public command dependencies")
	}
	if deps.RunnerExecutable != fixture.runner || deps.SupervisorOptions.ControlOwnerExecutable != fixture.controlOwner {
		t.Fatal("removing setup authority changed task or control executable selection")
	}
}

func TestPublicStatusRejectsStagedCapabilityFailureBeforeQueuedRunnerRepair(t *testing.T) {
	t.Parallel()
	fixture := newHistoricalSupervisorFixture(t, false)
	queued := fixture.queuedPredecessor().Prepare(t, fixture.component, fixture.store)
	// Author the same installed finite CLI with an incomplete add help surface.
	// Real capability parsing must fail before the queued runner is touched.
	source := strings.Replace(fixture.pairFiles().EditClient(), "--stashed --print-task-id", "--print-task-id", 1)
	execfixture.WriteExecutable(t, fixture.clientB, source)
	before := snapshotObservationPhaseRecords(t, fixture)
	queue := testfile.Read(t, fixture.statusPath)
	commands := observePhaseStatusCommands(fixture)
	deps := withSupervisorProbeRouting(t, fixture.dependencies(), fixture.component)
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--root", fixture.root, "status", fixture.req.TaskID, "--json"}, &stdout, &stderr, deps)
	response := historicalcommand.Decode(t, stdout.Bytes(), stderr.Bytes(), code)
	requireFaultedStatusResponse(t, code, response, pueue.ErrStagedCapability.Error())
	if response.Error != pueue.ErrStagedCapability.Error() || response.Pending != nil || response.Supervisor != nil || response.Admission != task.AdmissionUnknown.String() {
		t.Errorf("capability failure lost its canonical cause or invented task observation: %+v", response)
	}
	assertObservationPhaseRecords(t, before)
	testfile.Require(t, fixture.statusPath, queue)
	queued.RequireMetadata(t)
	queued.RequireHistory(t, fixture.root)
	fixture.evidence().Require(t, fixture.td)
	if !maps.Equal(queued.Before, queuedrepair.Snapshot(t, fixture.root)) {
		t.Error("failed capability probe published a runner repair receipt")
	}
	log := testfile.Read(t, fixture.commandLog)
	if bytes.Count(log, []byte("B parallel\n")) != 1 || bytes.Count(log, []byte("B add\n")) != 1 || bytes.Contains(log, []byte("B enqueue\n")) {
		t.Errorf("status did not reach exactly one scheduling attempt and failing add help probe: %q", log)
	}
	for _, argv := range commands() {
		// Parallelism precedes capability observation. No other mutation is
		// authorized by a failed staged capability probe.
		if slices.Contains(argv, "parallel") {
			continue
		}
		assertObservationPhaseNoMutation(t, [][]string{argv})
	}
}

func assertHistoricalQueuedRepair(t *testing.T, fixture *historicalSupervisorFixture, queued queuedrepair.Row, stopped bool) {
	t.Helper()
	after := queuedrepair.Snapshot(t, fixture.root)
	queuedrepair.RequireReceipts(t, fixture.successor, fixture.runner, queued.Before, after)
	commands := testfile.Read(t, fixture.commandLog)
	for _, command := range []string{"edit", "parallel"} {
		if bytes.Count(commands, []byte("B "+command+"\n")) != 1 {
			t.Fatalf("completed successor did not perform exactly one %s: %q", command, commands)
		}
	}
	queued.RequireEvidence(t, fixture.pairFiles())
	starts := testfile.Read(t, fixture.daemonStartLog)
	testfile.Write(t, fixture.commandLog, nil)
	if code, _, _ := runHistoricalStatusReconciliation(t, fixture); code != 0 {
		t.Fatalf("second completed-successor status exit=%d", code)
	}
	if !maps.Equal(after, queuedrepair.Snapshot(t, fixture.root)) {
		t.Fatal("second status published another repair receipt")
	}
	testfile.Require(t, fixture.daemonStartLog, starts)
	queued.RequireEvidence(t, fixture.pairFiles())
	queuedrepair.RequireNoMutation(t, fixture.commandLog)
	if !stopped {
		assertHistoricalQueuedSameID(t, fixture, queued)
		testfile.Require(t, fixture.daemonStartLog, starts)
		queued.RequireEvidence(t, fixture.pairFiles())
		if !maps.Equal(after, queuedrepair.Snapshot(t, fixture.root)) {
			t.Fatal("same-ID retry published another repair receipt")
		}
	}
}

func assertHistoricalQueuedSameID(t *testing.T, fixture *historicalSupervisorFixture, queued queuedrepair.Row) {
	t.Helper()
	deps := withSupervisorProbeRouting(t, fixture.dependencies(), fixture.component)
	deps.Catalog = fixtureContinuationDependencies(t, nil, fixture.clientB).Catalog
	result := dispatch(Arguments{Values: commandinput.Values{Root: fixture.root, TaskID: queued.Request.TaskID, Provider: queued.Request.Provider, Cwd: queued.Request.CanonicalCwd, Config: queued.Request.RequestedConfig, BriefBytes: queued.Brief}}, deps)
	if result.code != 0 || result.err != nil || result.response.TaskID != queued.Request.TaskID || !historicalcommand.Matches(result.response.Supervisor, 8) {
		t.Fatalf("same-ID dispatch lost the submitted A task through B: code=%d response=%+v err=%v", result.code, result.response, result.err)
	}
	queued.RequireMetadata(t)
	queuedrepair.RequireNoMutation(t, fixture.commandLog)
}
