package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalcommand"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalstate"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/preflightcase"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/schedulingreceipt"
	"github.com/hishamkaram/delegation-layer/internal/pueue/legacyref"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	supervisorbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/binding"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	supervisortaskcontrol "github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol"
	taskdeferral "github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol/deferral"
	taskobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/taskcontrol/observation"
	supervisorfixturepaths "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/paths"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	taskprojected "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/projected"
	taskqueuereconcile "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/queuereconcile"
	tasksuperroute "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/superroute"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/probefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalpair"
	applaunch "github.com/hishamkaram/delegation-layer/internal/app/testsupport/launch"
	probeprogram "github.com/hishamkaram/delegation-layer/internal/app/testsupport/probeinstall/program"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/runnerqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

func TestStatusDuringPreparedMigrationObservesExistingTask(t *testing.T) {
	t.Parallel()
	fixture := newHistoricalSupervisorFixturePaths(t)
	workspace, _ := prepareHistoricalSupervisorExecutables(t, fixture)
	fixture.options = historicalpair.Options()
	prepareHistoricalSupervisorTask(t, fixture, workspace)
	runnerqueue.Running(t, fixture.statusPath, fixture.req.RootID, fixture.req.TaskID, 7)
	prepareBusyAdmissionMigration(t, fixture.root, fixture.predecessor, fixture.options, fixture.component)
	journalPath := filepath.Join(fixture.root, ".supervisor", "migration.json")
	journalBefore := testfile.Read(t, journalPath)
	before := snapshotObservationPhaseRecords(t, fixture)
	commands := observePhaseStatusCommands(fixture)
	code, stdout, stderr, response := runHistoricalSupervisorCommand(t, fixture, []string{
		"--root", fixture.root, "status", fixture.req.TaskID, "--json",
	})
	if code != 0 || response.Admission != task.AdmissionAdmitted.String() || response.Liveness != task.LivenessRunning.String() || !historicalcommand.Matches(response.Supervisor, 7) {
		t.Errorf("prepared migration blocked existing-task observation: code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	if response.Supervisor == nil || response.Supervisor.State != string(queueprotocol.StateRunning) {
		t.Errorf("status did not report the existing Running row: %+v", response.Supervisor)
	}
	testfile.Require(t, journalPath, journalBefore)
	fixture.evidence().Require(t, fixture.td)
	assertObservationPhaseRecords(t, before)
	assertObservationPhaseNoMutation(t, commands())
}

func TestStatusDuringPreparedMigrationObservesQueuedAndReceiptedStashedTasks(t *testing.T) {
	t.Parallel()
	for _, state := range []queueprotocol.State{queueprotocol.StateQueued, queueprotocol.StateStashed} {
		t.Run(string(state), func(t *testing.T) {
			fixture := prepareHistoricalObservationPhase(t, state)
			prepareBusyAdmissionMigration(t, fixture.root, fixture.predecessor, fixture.options, fixture.component)
			before := snapshotObservationPhaseRecords(t, fixture)
			commands := observePhaseStatusCommands(fixture)
			code, stdout, stderr, response := runHistoricalSupervisorCommand(t, fixture, []string{
				"--root", fixture.root, "status", fixture.req.TaskID, "--json",
			})
			if code != 0 || response.Admission != task.AdmissionAdmitted.String() || response.Liveness != task.LivenessRunning.String() || !historicalcommand.Matches(response.Supervisor, 7) {
				t.Errorf("prepared %s observation failed: code=%d stdout=%s stderr=%s", state, code, stdout, stderr)
			}
			if response.Supervisor == nil || response.Supervisor.State != string(state) {
				t.Errorf("status changed the observed %s row: %+v", state, response.Supervisor)
			}
			fixture.evidence().Require(t, fixture.td)
			assertObservationPhaseRecords(t, before)
			assertObservationPhaseNoMutation(t, commands())
		})
	}
}

func TestStatusDuringPreparedMigrationRejectsInvalidStashedReceipts(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		fault string
		code  int
	}{
		{fault: "missing", code: 1},
		{fault: "invalid", code: 1},
		{fault: "mismatched-meta", code: 1},
		{fault: "mismatched-row", code: 0},
	} {
		t.Run(test.fault, func(t *testing.T) {
			fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateStashed)
			prepareBusyAdmissionMigration(t, fixture.root, fixture.predecessor, fixture.options, fixture.component)
			faultObservationPhaseReceipt(t, fixture, test.fault)
			before := snapshotObservationPhaseRecords(t, fixture)
			commands := observePhaseStatusCommands(fixture)
			code, stdout, stderr, response := runHistoricalSupervisorCommand(t, fixture, []string{
				"--root", fixture.root, "status", fixture.req.TaskID, "--json",
			})
			if code != test.code || response.Error == "" || response.Admission != task.AdmissionUnknown.String() {
				t.Errorf("%s Stashed receipt was accepted or misclassified: code=%d stdout=%s stderr=%s", test.fault, code, stdout, stderr)
			}
			if test.fault == "mismatched-row" && (response.Error != queueprotocol.ErrUnknown.Error() || response.Supervisor == nil || response.Supervisor.Matched || response.Supervisor.NumericTaskID == nil || *response.Supervisor.NumericTaskID != 8) {
				t.Errorf("missing receipted row lost its explicit uncertainty: %+v", response)
			}
			assertObservationPhaseRecords(t, before)
			assertObservationPhaseNoMutation(t, commands())
		})
	}
}

func TestStatusRejectsUnsafeMigrationProgressWithoutMutation(t *testing.T) {
	t.Parallel()
	for _, fault := range []string{"shutdown-requested", "foreign-predecessor"} {
		t.Run(fault, func(t *testing.T) {
			fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
			prepareBusyAdmissionMigration(t, fixture.root, fixture.predecessor, fixture.options, fixture.component)
			faultObservationPhaseJournal(t, fixture, fault)
			before := snapshotObservationPhaseRecords(t, fixture)
			commands := observePhaseStatusCommands(fixture)
			code, stdout, stderr, response := runHistoricalSupervisorCommand(t, fixture, []string{
				"--root", fixture.root, "status", fixture.req.TaskID, "--json",
			})
			if code == 0 || response.Error == "" || response.Admission == task.AdmissionAdmitted.String() {
				t.Errorf("unsafe %s journal granted observation: code=%d stdout=%s stderr=%s", fault, code, stdout, stderr)
			}
			fixture.evidence().Require(t, fixture.td)
			assertObservationPhaseRecords(t, before)
			assertObservationPhaseNoMutation(t, commands())
		})
	}
}

func TestPublicStatusRepairsCompleteCapabilitylessSchedulingReceipt(t *testing.T) {
	t.Parallel()
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	deps := fixture.dependencies()
	deps.InitialSupervisorExecutable = fixture.clientA
	control, cancelControl := supervisortimeout.ControlContextWithParent(t.Context(), fixture.options)
	defer cancelControl()
	warm, err := supervisorprivateadmission.PreparePrivateAdmissionSupervisorContext(control, deps.supervisorLookup(), fixture.store, fixture.options)
	if err != nil || warm == nil {
		t.Fatalf("prepare complete scheduling fixture: client=%v err=%v", warm, err)
	}
	if closeErr := warm.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if complete, completeErr := generationhistory.Complete(fixture.root, fixture.predecessor); completeErr != nil || !complete {
		t.Fatalf("scheduling control is not complete: complete=%t err=%v", complete, completeErr)
	}
	path := schedulingreceipt.Path(fixture.root)
	want := testfile.Read(t, path)
	schedulingreceipt.DropCapability(t, fixture.root)
	starts := testfile.Read(t, fixture.daemonStartLog)
	testfile.Write(t, fixture.commandLog, nil)
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--root", fixture.root, "status", fixture.req.TaskID, "--json"}, &stdout, &stderr, deps)
	response := historicalcommand.Decode(t, stdout.Bytes(), stderr.Bytes(), code)
	if code != 0 || response.Admission != task.AdmissionAdmitted.String() || !historicalcommand.Matches(response.Supervisor, 7) {
		t.Errorf("public status did not repair healthy scheduling: code=%d stdout=%s stderr=%s", code, &stdout, &stderr)
	}
	testfile.Require(t, path, want)
	testfile.Require(t, fixture.daemonStartLog, starts)
	commands := testfile.Read(t, fixture.commandLog)
	if count := bytes.Count(commands, []byte("A parallel\n")); count != 1 {
		t.Errorf("public status scheduling repair count=%d, want 1; commands=%q", count, commands)
	}
	fixture.evidence().Require(t, fixture.td)
}

func TestPublicStatusObservesCompletedHistoryThroughCompatiblePair(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name         string
		removeClient bool
		removeDaemon bool
	}{
		{name: "client-and-daemon", removeClient: true, removeDaemon: true},
		{name: "client-only", removeClient: true},
		{name: "daemon-only", removeDaemon: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			runObservationPhaseCompatiblePair(t, test.removeClient, test.removeDaemon)
		})
	}
}

func TestPublicStatusObservesHistoricalCopyPublicationThroughInstalledPair(t *testing.T) {
	t.Parallel()
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	legacy := fixture.predecessor
	directory := filepath.Join(fixture.root, ".supervisor", "pueue-pair-"+strings.Repeat("a", 64))
	legacy.ClientExecutable, legacy.DaemonExecutable = filepath.Join(directory, "pueue"), filepath.Join(directory, "pueued")
	legacy.ExecutableIdentity = ""
	legacy.ClientSHA256, legacy.DaemonSHA256 = strings.Repeat("b", 64), strings.Repeat("c", 64)
	// Metadata-only presence exercises the warm probe's stat shortcut. Empty
	// directories cannot execute; no historical program is created or hashed.
	for _, path := range []string{legacy.ClientExecutable, legacy.DaemonExecutable} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	publication, err := controlrecord.MarshalCanonical(generationrecord.BindingRecord{SchemaVersion: task.SchemaVersion, Binding: legacy})
	if err != nil {
		t.Fatal(err)
	}
	daemon, err := controlrecord.MarshalCanonical(generationrecord.IdentityFor(legacy))
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"supervisor.identity.json": publication, "daemon.identity.json": daemon} {
		if err = os.WriteFile(filepath.Join(fixture.root, ".supervisor", name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if !legacyref.IsLegacyStateSupervisorClient(fixture.root, legacy) {
		t.Fatal("publication is not a recognized historical copy")
	}
	if missing, missingErr := pueue.PrivateSupervisorPairMissing(legacy); missingErr != nil || missing {
		t.Fatalf("historical path presence precondition failed: missing=%t err=%v", missing, missingErr)
	}
	testfile.Write(t, fixture.commandLog, nil)
	before := snapshotObservationPhaseRecords(t, fixture)
	configBefore := testfile.Read(t, legacy.ConfigPath)
	commands := observePhaseStatusCommands(fixture)
	deps := fixture.dependencies()
	deps.InitialSupervisorExecutable = fixture.clientA
	code, stdout, stderr, response := runHistoricalSupervisorCommandWithDependencies(t, []string{
		"--root", fixture.root, "status", fixture.req.TaskID, "--json",
	}, deps)
	assertObservationPhaseCompatibleResponse(t, code, stdout, stderr, response)
	if log := testfile.Read(t, fixture.commandLog); !bytes.Contains(log, []byte("A status\n")) {
		t.Errorf("status did not use the installed client: %q", log)
	}
	testfile.Require(t, legacy.ConfigPath, configBefore)
	fixture.evidence().Require(t, fixture.td)
	assertObservationPhaseRecords(t, before)
	assertObservationPhaseNoMutation(t, commands())
}

func runObservationPhaseCompatiblePair(t *testing.T, removeClient, removeDaemon bool) {
	t.Helper()
	fixture := prepareObservationPhasePublishedInstallation(t)
	currentClient, currentDaemon := installObservationPhaseCompatiblePair(t, fixture, removeDaemon)
	if currentClient == fixture.successor.ClientExecutable {
		t.Fatal("compatible recovery fixture did not retain separate published and available pairs")
	}
	if !removeDaemon && currentDaemon != fixture.successor.DaemonExecutable {
		t.Fatal("client-only compatible selection changed the canonical daemon path")
	}
	var missingPaths []string
	if removeClient {
		missingPaths = append(missingPaths, fixture.successor.ClientExecutable)
	}
	if removeDaemon {
		missingPaths = append(missingPaths, fixture.successor.DaemonExecutable)
	}
	for _, path := range missingPaths {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	before := snapshotObservationPhaseRecords(t, fixture)
	historyPath := filepath.Join(fixture.root, ".supervisor", "migration-history.json")
	history := testfile.Read(t, historyPath)
	commands := observePhaseStatusCommands(fixture)
	deps := fixture.dependencies()
	deps.InitialSupervisorExecutable = currentClient
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--root", fixture.root, "status", fixture.req.TaskID, "--json"}, &stdout, &stderr, deps)
	response := historicalcommand.Decode(t, stdout.Bytes(), stderr.Bytes(), code)
	assertObservationPhaseCompatibleResponse(t, code, stdout.Bytes(), stderr.Bytes(), response)
	for _, path := range missingPaths {
		if _, statErr := os.Stat(path); !errors.Is(statErr, os.ErrNotExist) {
			t.Errorf("compatible observation repaired a missing published executable: %s err=%v", path, statErr)
		}
	}
	if log := testfile.Read(t, fixture.commandLog); !bytes.Contains(log, []byte("C status\n")) {
		t.Errorf("status did not use the current compatible pair: %q", log)
	}
	testfile.Require(t, historyPath, history)
	fixture.evidence().Require(t, fixture.td)
	assertObservationPhaseRecords(t, before)
	assertObservationPhaseNoMutation(t, commands())
}

func assertObservationPhaseCompatibleResponse(t *testing.T, code int, stdout, stderr []byte, response controlresponse.Envelope) {
	t.Helper()
	if code != 0 || response.Error != "" || response.Admission != task.AdmissionAdmitted.String() || response.Liveness != task.LivenessRunning.String() || !historicalcommand.Matches(response.Supervisor, 7) {
		t.Errorf("compatible pair could not observe completed historical task: code=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	if response.Supervisor == nil || response.Supervisor.State != string(queueprotocol.StateRunning) {
		t.Errorf("compatible observation did not retain the actual Running state: %+v", response.Supervisor)
	}
}

func prepareObservationPhasePublishedInstallation(t *testing.T) *historicalSupervisorFixture {
	t.Helper()
	fixture := newHistoricalSupervisorFixturePaths(t)
	workspace, legacyDir := prepareHistoricalSupervisorExecutables(t, fixture)
	fixture.options = historicalpair.Options()
	prepareHistoricalSupervisorTask(t, fixture, workspace)
	completeHistoricalSupervisorFixtureMigration(t, fixture, legacyDir, false)
	testfile.Write(t, fixture.commandLog, nil)
	// Preserve the original fixture owner even if the test removes its selected
	// installed member: re-author owned source before its native cleanup runs.
	t.Cleanup(func() {
		pid := filepath.Join(fixture.root, ".supervisor", "run", "pueue.pid")
		execfixture.WriteExecutable(t, fixture.clientB, historicalpair.Client("B", fixture.readyPath, pid, fixture.statusPath, fixture.commandLog))
		execfixture.WriteExecutable(t, fixture.daemonB, historicalpair.Daemon("B", fixture.readyPath, pid, fixture.daemonStartLog))
	})
	return fixture
}

func installObservationPhaseCompatiblePair(t *testing.T, fixture *historicalSupervisorFixture, replaceDaemon bool) (string, string) {
	t.Helper()
	base := filepath.Join(filepath.Dir(fixture.root), "compatible")
	client, daemon := filepath.Join(base, "pueue"), filepath.Join(base, "pueued")
	pidPath := filepath.Join(fixture.root, ".supervisor", "run", "pueue.pid")
	execfixture.WriteExecutable(t, client, historicalpair.Client("C", fixture.readyPath, pidPath, fixture.statusPath, fixture.commandLog))
	if replaceDaemon {
		execfixture.WriteExecutable(t, daemon, historicalpair.Daemon("C", fixture.readyPath, pidPath, fixture.daemonStartLog))
	} else {
		if err := os.Symlink(fixture.successor.DaemonExecutable, daemon); err != nil {
			t.Fatal(err)
		}
		daemon = fixture.successor.DaemonExecutable
	}
	return client, daemon
}

func TestHeldSupervisorDuringPreparedMigrationRefusesParallelSetter(t *testing.T) {
	store, deps, legacy, owner := newOwnedSupervisorProbeTestFixture(t)
	control, cancelControl := supervisortimeout.ControlContextWithParent(t.Context(), deps.SupervisorOptions)
	defer cancelControl()
	held, err := supervisorprivateadmission.PreparePrivateAdmissionSupervisorContext(control, deps.supervisorLookup(), store, componentfixture.PublicationOptions(t, store.Root, owner, deps.SupervisorOptions))
	if err != nil || held == nil {
		t.Fatalf("prepare complete held client: client=%v err=%v", held, err)
	}
	t.Cleanup(func() {
		if closeErr := held.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if complete, completeErr := generationhistory.Complete(store.Root, held.Binding()); completeErr != nil || !complete {
		t.Fatalf("held client was not prepared from a complete phase: complete=%t err=%v", complete, completeErr)
	}
	prepareBusyAdmissionMigration(t, store.Root, legacy.Binding(), deps.SupervisorOptions, owner)
	if complete, completeErr := generationhistory.Complete(store.Root, held.Binding()); completeErr != nil || complete {
		t.Fatalf("migration did not invalidate the held client's complete phase: complete=%t err=%v", complete, completeErr)
	}
	base := filepath.Join(store.Root, ".supervisor")
	parallelPath := filepath.Join(base, "parallel")
	parallelBefore := testfile.Read(t, parallelPath)
	journalPath := filepath.Join(base, "migration.json")
	journalBefore := testfile.Read(t, journalPath)
	err = pueue.WithBootstrapLock(t.Context(), store.Root, func() error {
		_, setErr := held.SetPrivateDefaultParallelTasksWithBootstrapLock(t.Context(), store.Root, 0)
		return setErr
	})
	if !errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
		t.Errorf("prepared held-client parallel setter error = %v, want migration required", err)
	}
	testfile.Require(t, parallelPath, parallelBefore)
	testfile.Require(t, journalPath, journalBefore)
}

func TestStashedStatusConsumerDefersWhenCompleteClientBecomesPrepared(t *testing.T) {
	t.Parallel()
	for _, fault := range []string{"matching", "missing", "invalid", "mismatched-meta"} {
		t.Run(fault, func(t *testing.T) {
			runLateStashedObservationPhase(t, fault)
		})
	}
}

func TestReconcileStatusDoesNotReusePriorMaintenanceDeferral(t *testing.T) {
	t.Parallel()
	prepared := prepareHistoricalObservationPhase(t, queueprotocol.StateStashed)
	preparedClient := prepareCompleteStashedObservationClient(t, prepared)
	prepareBusyAdmissionMigration(t, prepared.root, prepared.predecessor, prepared.options, prepared.component)
	var observed taskprojected.Observation
	queue, err := taskqueuereconcile.ReconcileStatusWithClient(
		t.Context(), prepared.root, prepared.td, &prepared.req, &prepared.meta,
		prepared.submit.SpecSHA256, prepared.submit.MetaSHA256, preparedClient, &observed,
	)
	assertLateStashedReceiptError(t, "matching", err, nil)
	assertLateStashedObservationResult(t, "matching", queue, observed)
	if !observed.MaintenanceDeferred {
		t.Fatal("first prepared consumer did not establish the deferral reuse precondition")
	}

	healthy := prepareHistoricalObservationPhase(t, queueprotocol.StateStashed)
	commands := observePhaseStatusCommands(healthy)
	prepareCompleteStashedObservationClient(t, healthy)
	before := snapshotObservationPhaseRecords(t, healthy)
	commandOffset := len(commands())
	queue, err = taskqueuereconcile.ReconcileStatus(
		t.Context(), healthy.root, healthy.td, &healthy.req, &healthy.meta,
		healthy.submit.SpecSHA256, healthy.submit.MetaSHA256,
		tasksuperroute.SupervisorOptions{Options: healthy.options, Lookup: installation.ExecutableLookup{InitialExecutable: healthy.clientA}, OpenStore: openNativeSupervisorStore}, &observed,
	)
	if err != nil || !queue.Matched || observed.Admission != task.AdmissionAdmitted {
		t.Errorf("healthy poll could not recover the receipted Stashed task: queue=%+v observed=%+v err=%v", queue, observed, err)
	}
	if observed.MaintenanceDeferred || observed.MaintenanceError != nil {
		t.Errorf("healthy poll retained another invocation's deferral: %+v", observed)
	}
	enqueues := 0
	for _, argv := range commands()[commandOffset:] {
		if slices.Contains(argv, "enqueue") && !slices.Contains(argv, "--help") {
			enqueues++
		}
	}
	if enqueues != 1 {
		t.Errorf("healthy poll attempted %d enqueues, want 1", enqueues)
	}
	healthy.evidence().Require(t, healthy.td)
	assertObservationPhaseRecords(t, before)
}

func runLateStashedObservationPhase(t *testing.T, fault string) {
	t.Helper()
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateStashed)
	commands := observePhaseStatusCommands(fixture)
	client := prepareCompleteStashedObservationClient(t, fixture)
	prepareBusyAdmissionMigration(t, fixture.root, fixture.predecessor, fixture.options, fixture.component)
	if fault != "matching" {
		faultObservationPhaseReceipt(t, fixture, fault)
	}
	before := snapshotObservationPhaseRecords(t, fixture)
	_, savedReceiptErr := fixture.td.ReadSupervisorReceipt()
	commandOffset := len(commands())
	var observed taskprojected.Observation
	queue, err := taskqueuereconcile.ReconcileStatusWithClient(
		t.Context(), fixture.root, fixture.td, &fixture.req, &fixture.meta,
		fixture.submit.SpecSHA256, fixture.submit.MetaSHA256, client, &observed,
	)
	assertLateStashedReceiptError(t, fault, err, savedReceiptErr)
	assertLateStashedObservationResult(t, fault, queue, observed)
	consumerCommands := commands()[commandOffset:]
	assertObservationPhaseNoMutation(t, consumerCommands)
	statuses := 0
	for _, argv := range consumerCommands {
		if slices.Contains(argv, "status") {
			statuses++
		}
	}
	wantStatuses := 0
	if fault == "matching" || fault == "missing" {
		wantStatuses = 2
	}
	if statuses != wantStatuses {
		t.Errorf("late %s receipt made %d status commands, want %d", fault, statuses, wantStatuses)
	}
	assertObservationPhaseRecords(t, before)
	if fault == "matching" {
		fixture.evidence().Require(t, fixture.td)
	}
}

func prepareCompleteStashedObservationClient(t *testing.T, fixture *historicalSupervisorFixture) *pueue.Client {
	t.Helper()
	prepared, err := taskobservation.ObserveTaskSupervisorWithOptions(
		t.Context(), fixture.store, fixture.predecessor, &fixture.meta,
		supervisortaskcontrol.TaskSupervisorObservationOptions{
			Control: fixture.options, Lookup: installation.ExecutableLookup{InitialExecutable: fixture.clientA},
			RunnerExecutable: fixture.runner, OpenStore: openNativeSupervisorStore,
		},
	)
	probefixture.SettleSupervisorProbeTestClient(t, prepared.Client, err)
	if err != nil || prepared.Client == nil || prepared.MaintenanceDeferred || prepared.MaintenanceError != nil {
		t.Fatalf("initial complete Stashed preparation deferred or failed: prepared=%+v err=%v", prepared, err)
	}
	if complete, completeErr := generationhistory.Complete(fixture.root, prepared.Client.RuntimeBinding()); completeErr != nil || !complete {
		t.Fatalf("initial Stashed client did not retain the Complete phase: complete=%t err=%v", complete, completeErr)
	}
	return prepared.Client
}

func assertLateStashedReceiptError(t *testing.T, fault string, err, savedReceiptErr error) {
	t.Helper()
	wantErr := error(nil)
	switch fault {
	case "matching":
	case "missing":
		wantErr = task.ErrEvidenceFault
	case "invalid":
		if err == nil || savedReceiptErr == nil || err.Error() != savedReceiptErr.Error() {
			t.Errorf("late malformed receipt lost its canonical decoder refusal: got=%v want=%v", err, savedReceiptErr)
		}
		return
	case "mismatched-meta":
		wantErr = taskfault.ErrIdentityMismatch
	default:
		t.Fatalf("unknown late Stashed receipt case %q", fault)
	}
	if !errors.Is(err, wantErr) {
		t.Errorf("late %s receipt reconciliation error=%v, want %v", fault, err, wantErr)
	}
}

func assertLateStashedObservationResult(t *testing.T, fault string, queue queueobservation.Observation, observed taskprojected.Observation) {
	t.Helper()
	if fault == "matching" && observed.Admission != task.AdmissionAdmitted {
		t.Errorf("matching late Stashed receipt lost admission: %+v", observed)
	}
	if fault != "matching" && observed.Admission != task.AdmissionUnknown {
		t.Errorf("late %s receipt invented admission: %+v", fault, observed)
	}
	assertLateStashedDeferral(t, fault, queue, observed)
}

func assertLateStashedDeferral(t *testing.T, fault string, queue queueobservation.Observation, observed taskprojected.Observation) {
	t.Helper()
	if fault == "invalid" || fault == "mismatched-meta" {
		if observed.MaintenanceDeferred || observed.MaintenanceError != nil || queue.Matched {
			t.Errorf("invalid durable receipt reached late Stashed deferral: queue=%+v observed=%+v", queue, observed)
		}
		return
	}
	if !queue.Matched || queue.State != queueprotocol.StateStashed || queue.NumericTaskID != 7 {
		t.Errorf("late Stashed deferral lost the actual row: %+v", queue)
	}
	if !observed.AdmissionObserved || !observed.MaintenanceDeferred || !taskdeferral.TaskMaintenanceCompletionRefused(observed.MaintenanceError) {
		t.Errorf("late Stashed deferral lost its typed pre-mutation refusal: %+v", observed)
	}
	if observed.Supervisor == nil || !observed.Supervisor.Matched || observed.Supervisor.State != string(queueprotocol.StateStashed) {
		t.Errorf("late Stashed deferral invented a supervisor state: %+v", observed.Supervisor)
	}
}

func prepareHistoricalObservationPhase(t *testing.T, state queueprotocol.State) *historicalSupervisorFixture {
	t.Helper()
	fixture := newHistoricalSupervisorFixturePaths(t)
	workspace, _ := prepareHistoricalSupervisorExecutables(t, fixture)
	fixture.options = historicalpair.Options()
	prepareHistoricalSupervisorTask(t, fixture, workspace)
	writeObservationPhaseStatus(t, fixture, state)
	return fixture
}

func writeObservationPhaseStatus(t *testing.T, fixture *historicalSupervisorFixture, state queueprotocol.State) {
	t.Helper()
	runnerqueue.Running(t, fixture.statusPath, fixture.req.RootID, fixture.req.TaskID, 7)
	switch state {
	case queueprotocol.StateRunning:
	case queueprotocol.StateStashed:
		runnerqueue.Stashed(t, fixture.statusPath, fixture.req.RootID, fixture.req.TaskID, 7)
	case queueprotocol.StateQueued:
		writeObservationPhaseQueuedStatus(t, fixture.statusPath)
	case queueprotocol.StateUnknown, queueprotocol.StateEnded:
		t.Fatalf("unsupported observation fixture state %q", state)
	default:
		t.Fatalf("unsupported observation fixture state %q", state)
	}
	jobs, err := queuestatus.ParseStatus(testfile.Read(t, fixture.statusPath), fixture.predecessor.ObservedVersion)
	if err != nil || len(jobs) != 1 || jobs[0].ID != 7 || jobs[0].State != state {
		t.Fatalf("fixture did not publish actual %s status: jobs=%+v err=%v", state, jobs, err)
	}
}

func writeObservationPhaseQueuedStatus(t *testing.T, path string) {
	t.Helper()
	var status, tasks, row map[string]json.RawMessage
	data := testfile.Read(t, path)
	if err := controlrecord.DecodeStrict(data, &status); err != nil {
		t.Fatal(err)
	}
	if err := controlrecord.DecodeStrict(status["tasks"], &tasks); err != nil {
		t.Fatal(err)
	}
	if err := controlrecord.DecodeStrict(tasks["7"], &row); err != nil {
		t.Fatal(err)
	}
	row["status"] = json.RawMessage(`{"Queued":{"enqueued_at":"2026-09-14T00:00:00.123456789Z"}}`)
	encoded, err := controlrecord.MarshalCanonical(row)
	if err != nil {
		t.Fatal(err)
	}
	tasks["7"] = encoded
	encoded, err = controlrecord.MarshalCanonical(tasks)
	if err != nil {
		t.Fatal(err)
	}
	status["tasks"] = encoded
	encoded, err = controlrecord.MarshalCanonical(status)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
}

func faultObservationPhaseReceipt(t *testing.T, fixture *historicalSupervisorFixture, fault string) {
	t.Helper()
	path := filepath.Join(fixture.td.Dir, "supervisor.ref.json")
	var data []byte
	switch fault {
	case "missing":
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		return
	case "invalid":
		data = []byte("{}\n")
	case "mismatched-meta", "mismatched-row":
		receipt := fixture.receipt
		if fault == "mismatched-meta" {
			receipt.MetaSHA256 = taskdigest.ComputeSHA256([]byte("different admission metadata"))
		} else {
			receipt.NumericTaskID = 8
		}
		var err error
		data, err = controlrecord.MarshalCanonical(receipt)
		if err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("unknown receipt fault %q", fault)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func faultObservationPhaseJournal(t *testing.T, fixture *historicalSupervisorFixture, fault string) {
	t.Helper()
	path := filepath.Join(fixture.root, ".supervisor", "migration.json")
	var record generationrecord.MigrationRecord
	historicalstate.Read(t, path, &record)
	switch fault {
	case "shutdown-requested":
		// A schema-valid pending shutdown cannot grant read-only observation.
		record.LegacyPID = 101
		record.LegacyProcessStart = "recorded-predecessor-start"
		record.LegacyShutdownRequested = true
	case "foreign-predecessor":
		record.Legacy.Executable += "-unrelated"
	default:
		t.Fatalf("unknown migration fault %q", fault)
	}
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

type observationPhaseRecord struct {
	data []byte
	info os.FileInfo
}

func snapshotObservationPhaseRecords(t *testing.T, fixture *historicalSupervisorFixture) map[string]observationPhaseRecord {
	t.Helper()
	paths := []string{fixture.daemonStartLog}
	for _, name := range []string{"migration.json", "legacy-supervisor.json", "supervisor.identity.json", "daemon.identity.json", "ordinary-scheduling.json", "pueue-pair.json"} {
		paths = append(paths, filepath.Join(fixture.root, ".supervisor", name))
	}
	for _, name := range []string{"task.json", "meta.json", "submit.json", "supervisor.ref.json"} {
		paths = append(paths, filepath.Join(fixture.td.Dir, name))
	}
	before := make(map[string]observationPhaseRecord, len(paths))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if errors.Is(err, os.ErrNotExist) {
			before[path] = observationPhaseRecord{}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		before[path] = observationPhaseRecord{data: data, info: info}
	}
	return before
}

func assertObservationPhaseRecords(t *testing.T, before map[string]observationPhaseRecord) {
	t.Helper()
	for path, want := range before {
		info, err := os.Stat(path)
		if want.info == nil {
			if !errors.Is(err, os.ErrNotExist) {
				t.Errorf("status created an absent record: path=%s err=%v", path, err)
			}
			continue
		}
		if err != nil {
			t.Error(err)
			continue
		}
		data := testfile.Read(t, path)
		if !bytes.Equal(data, want.data) || info.Mode() != want.info.Mode() || !info.ModTime().Equal(want.info.ModTime()) || !os.SameFile(info, want.info) {
			t.Errorf("status changed durable record bytes, mode, time, or inode: %s", path)
		}
	}
}

func observePhaseStatusCommands(fixture *historicalSupervisorFixture) func() [][]string {
	var lock sync.Mutex
	var commands [][]string
	fixture.options.Observer = func(event queueprotocol.CommandEvent) {
		if event.Stage != "entry" {
			return
		}
		lock.Lock()
		defer lock.Unlock()
		commands = append(commands, slices.Clone(event.Argv))
	}
	return func() [][]string {
		lock.Lock()
		defer lock.Unlock()
		return slices.Clone(commands)
	}
}

func assertObservationPhaseNoMutation(t *testing.T, commands [][]string) {
	t.Helper()
	for _, argv := range commands {
		for _, forbidden := range []string{"edit", "enqueue", "add", "parallel", "shutdown", "kill", "remove"} {
			if slices.Contains(argv, forbidden) && !slices.Contains(argv, "--help") {
				t.Errorf("observational status attempted supervisor mutation: %q", argv)
			}
		}
	}
}

func TestStatusExternalClientReplacementObservesPublishedDaemon(t *testing.T) {
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	if complete, err := generationhistory.Complete(fixture.root, fixture.predecessor); err != nil || !complete {
		t.Fatalf("external generation is not complete: complete=%t err=%v", complete, err)
	}
	pid := filepath.Join(fixture.root, ".supervisor", "run", "pueue.pid")
	execfixture.WriteExecutable(t, fixture.clientA, historicalpair.Client("A", fixture.readyPath, pid, fixture.statusPath, fixture.commandLog)+"\n# compatible installed client update\n")
	before := snapshotObservationPhaseRecords(t, fixture)
	commands := observePhaseStatusCommands(fixture)
	client, err := supervisorbinding.RecoverPrivateClient(t.Context(), fixture.store, fixture.predecessor, fixture.options, installation.ExecutableLookup{InitialExecutable: fixture.clientB})
	probefixture.SettleSupervisorProbeTestClient(t, client, err)
	if err != nil || client == nil {
		t.Fatalf("canonical compatible recovery failed: client=%v err=%v", client, err)
	}
	runtime := client.RuntimeBinding()
	if runtime.ExecutableIdentity != execidentity.ExecutableIdentityInstalledPathV1 || runtime.ClientSHA256 != "" || runtime.DaemonSHA256 != "" || client.Binding() != fixture.predecessor || runtime.DaemonExecutable != fixture.predecessor.DaemonExecutable {
		t.Fatalf("installed client update changed canonical authority: saved=%+v runtime=%+v", fixture.predecessor, runtime)
	}
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--root", fixture.root, "status", fixture.req.TaskID, "--json"}, &stdout, &stderr, fixture.dependencies())
	response := historicalcommand.Decode(t, stdout.Bytes(), stderr.Bytes(), code)
	assertObservationPhaseCompatibleResponse(t, code, stdout.Bytes(), stderr.Bytes(), response)
	fixture.evidence().Require(t, fixture.td)
	assertObservationPhaseRecords(t, before)
	assertObservationPhaseNoMutation(t, commands())
}

func TestDispatchDuringPreparedMigrationRefusesBeforeTaskCreation(t *testing.T) {
	store, deps, legacy, owner := newOwnedSupervisorProbeTestFixture(t)
	deps = withSupervisorProbeRouting(t, deps, owner)
	control, cancelControl := supervisortimeout.ControlContextWithParent(t.Context(), deps.SupervisorOptions)
	defer cancelControl()
	warm, err := supervisorprivateadmission.PreparePrivateAdmissionSupervisorContext(control, deps.supervisorLookup(), store, componentfixture.PublicationOptions(t, store.Root, owner, deps.SupervisorOptions))
	if err != nil || warm == nil {
		t.Fatalf("prepare complete admission fixture: client=%v err=%v", warm, err)
	}
	if err = warm.Close(); err != nil {
		t.Fatal(err)
	}
	prepareBusyAdmissionMigration(t, store.Root, legacy.Binding(), deps.SupervisorOptions, owner)
	journalPath := filepath.Join(store.Root, ".supervisor", "migration.json")
	journalBefore := testfile.Read(t, journalPath)
	provider := preflightcase.Fixture{Root: store.Root, Cwd: supervisorfixturepaths.CanonicalTempDir(t)}
	deps.Catalog = preflightcase.Catalog(t, provider.Candidate)
	deps.RunnerExecutable = applaunch.Executable(t)
	deps.PublisherVersion = "prepared-admission-test"
	brief := filepath.Join(provider.Cwd, "brief.md")
	if err = os.WriteFile(brief, []byte("must not create an ordinary task while migration is prepared"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	code := Run([]string{
		"--root", store.Root, "dispatch", "--provider", "fixture:preflight",
		"--cwd", provider.Cwd, "--brief", brief, "--runner", deps.RunnerExecutable,
		"--permission", "read-only", "--budget", "1m", "--json",
	}, &stdout, &stderr, deps)
	var response controlresponse.Envelope
	if err = json.Unmarshal(stdout.Bytes(), &response); err != nil {
		t.Fatalf("decode dispatch response: %v; stdout=%s stderr=%s", err, &stdout, &stderr)
	}
	if code != 2 || response.TaskRecord != "not_created" || response.Failure == nil || response.Failure.Code != "supervisor_upgrade_required" {
		t.Errorf("prepared migration lost pre-admission guidance: code=%d response=%s", code, &stdout)
	}
	if response.Failure != nil && (response.Failure.Stage != "start-supervisor" || response.Failure.NextAction != "run_supervisor_migrate") {
		t.Errorf("prepared migration lost its recovery command: %+v", response.Failure)
	}
	if response.TaskID == "" {
		t.Fatal("dispatch did not identify the refused request")
	}
	if _, statErr := os.Stat(filepath.Join(store.Root, "tasks", response.TaskID)); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("prepared migration created an ordinary task: %v", statErr)
	}
	testfile.Require(t, journalPath, journalBefore)
}

func prepareBusyAdmissionMigration(t *testing.T, root string, binding supervisorref.SupervisorRef, options pueue.Options, owner *componentfixture.Owner) {
	t.Helper()
	options = componentfixture.PublicationOptions(t, root, owner, options)
	path := filepath.Join(supervisorfixturepaths.CanonicalTempDir(t), "next-pueued")
	probeprogram.Daemon(t, path)
	options.PrivateMigrationAuthorizer = func(context.Context, string, supervisorref.SupervisorRef, []queuestatus.Job) error {
		return pueue.ErrPrivateSupervisorMigrationBusy
	}
	err := pueue.WithBootstrapLockContext(t.Context(), root, func(ctx context.Context) error {
		successor, prepareErr := pueue.PreparePrivateForMigrationWithLock(ctx, binding.ClientExecutable, path, root, options)
		if prepareErr != nil {
			return errors.Join(prepareErr, successor.CloseAfterPending(prepareErr))
		}
		migrationErr := successor.MigratePrivateSupervisorWithLock(ctx, root)
		return errors.Join(migrationErr, successor.CloseAfterPending(migrationErr))
	})
	if !errors.Is(err, pueue.ErrPrivateSupervisorMigrationBusy) {
		t.Fatalf("fixture did not retain a prepared migration: %v", err)
	}
	if !strings.HasPrefix(binding.Endpoint, "unix:") {
		t.Fatal("admission fixture must retain a live private endpoint")
	}
}
