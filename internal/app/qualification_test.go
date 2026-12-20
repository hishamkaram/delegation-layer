package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	admissioninspect "github.com/hishamkaram/delegation-layer/internal/admission/inspect"
	admissionrequest "github.com/hishamkaram/delegation-layer/internal/admission/request"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/probefixture"
	admissionstagefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	"github.com/hishamkaram/delegation-layer/internal/app/shellword"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/groupmigration"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalpair"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/retargetsocket"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rootstatus"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/settlementcase"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskimage"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider/ccr"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	supervisorcontinuation "github.com/hishamkaram/delegation-layer/internal/supervisor/continuation"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	supervisorgroup "github.com/hishamkaram/delegation-layer/internal/supervisor/group"
	supervisorprivateadmission "github.com/hishamkaram/delegation-layer/internal/supervisor/privateadmission"
	execfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/executable"
	supervisorfixturepair "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/pair"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestPublicSupervisorStatusReportsHistoricalReadiness(t *testing.T) {
	t.Parallel()
	for _, group := range []bool{false, true} {
		for _, missing := range []bool{false, true} {
			name := map[bool]string{false: "no inspection group", true: "inspection group"}[group] + "/" + map[bool]string{false: "installation present", true: "installation missing"}[missing]
			t.Run(name, func(t *testing.T) {
				runHistoricalStatusReadinessScenario(t, group, missing)
			})
		}
	}
}

func runHistoricalStatusReadinessScenario(t *testing.T, group, missing bool) {
	t.Helper()
	fixture := newHistoricalInstallationMigrationFixture(t, missing)
	prepareClosedHistoricalStatusFixture(t, fixture)
	if group {
		generationrecord.WriteGroup(t, fixture.store, fixture.predecessor)
	}
	deps := fixture.dependencies()
	ready := supervisorStatus(fixture.root, deps, supervisorview.New("status"))
	// A compatible historical daemon remains usable; installation drift is advisory.
	assertReadyHistoricalSupervisorStatus(t, ready, "run_supervisor_ensure_owner")
	fixture.pairFiles().Stop(t, fixture.component, fixture.options, fixture.predecessorClient)
	configPath := supervisorroot.ConfigPath(fixture.root)
	configBefore := testfile.Read(t, configPath)
	privateBefore := supervisorfixturepair.CapturePairFaultWitness(t, filepath.Dir(configPath))
	startsBefore := testfile.Read(t, fixture.daemonStartLog)
	taskBefore := taskimage.Capture(t, fixture.root, fixture.req.TaskID)
	result := supervisorStatus(fixture.root, deps, supervisorview.New("status"))
	assertStoppedHistoricalSupervisorStatus(t, result)
	supervisorfixturepair.AssertPairFaultWitness(t, filepath.Dir(configPath), privateBefore)
	if !bytes.Equal(configBefore, testfile.Read(t, configPath)) || !bytes.Equal(startsBefore, testfile.Read(t, fixture.daemonStartLog)) {
		t.Fatal("status changed historical config or started a daemon")
	}
	if after := taskimage.Capture(t, fixture.root, fixture.req.TaskID); !taskimage.Equal(taskBefore, after) {
		t.Fatal("status changed historical task bytes")
	}
}

func assertReadyHistoricalSupervisorStatus(t *testing.T, result commandResult, wantAction string) {
	t.Helper()
	control := result.response.SupervisorControl
	if result.code != 0 || result.err != nil || control == nil || control.NextAction != wantAction || control.LegacyReachability != "ready" || control.ReasonCode != "" {
		t.Fatalf("ready historical status changed: code=%d control=%+v err=%v", result.code, control, result.err)
	}
}

func assertStoppedHistoricalSupervisorStatus(t *testing.T, result commandResult) {
	t.Helper()
	if result.code != 1 || !errors.Is(result.err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("stopped historical status lost its refusal: code=%d err=%v", result.code, result.err)
	}
	var output bytes.Buffer
	if err := responsejson.WriteResponse(&output, "supervisor", &result.response, result.err); err != nil {
		t.Fatal(err)
	}
	var decoded controlresponse.Envelope
	if err := json.Unmarshal(output.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	control := decoded.SupervisorControl
	if control == nil || control.LegacyReachability != "unreachable" || control.ActiveWork != "unknown" || control.ReasonCode != "historical_target_not_ready" || control.NextAction != "stop_and_report" {
		t.Fatalf("stopped historical status invited a migrate loop: %+v", control)
	}
	if !strings.Contains(decoded.Error, "Automatic migration of a stopped historical generation is unavailable") || strings.Contains(decoded.Error, "supervisor migrate") {
		t.Fatalf("historical status omitted its limitation: %s", decoded.Error)
	}
}

type historicalStatusMigrationPhase struct {
	name       string
	progress   generationrecord.MigrationRecord
	wantAction string
	wantReason string
}

// These schema-valid journal phases are DATA fixtures for public guidance.
// They do not prove native shutdown, process identity or successful replay.
func TestHistoricalSupervisorStatusAndDispatchRespectMigrationPhase(t *testing.T) {
	t.Parallel()
	for _, phase := range []historicalStatusMigrationPhase{
		{name: "prepared", wantAction: "stop_and_report", wantReason: "historical_target_not_ready"},
		{name: "shutdown requested", progress: generationrecord.MigrationRecord{LegacyPID: 101, LegacyProcessStart: "recorded-predecessor-start", LegacyShutdownRequested: true}, wantAction: "run_supervisor_migrate"},
		{name: "shutdown dispatched", progress: generationrecord.MigrationRecord{LegacyPID: 101, LegacyProcessStart: "recorded-predecessor-start", LegacyShutdownRequested: true, LegacyShutdownDispatched: true}, wantAction: "run_supervisor_migrate"},
		{name: "legacy stopped", progress: generationrecord.MigrationRecord{LegacyPID: 101, LegacyStopped: true}, wantAction: "run_supervisor_migrate"},
	} {
		for _, group := range []bool{false, true} {
			t.Run(phase.name+"/"+map[bool]string{false: "groupless", true: "group"}[group], func(t *testing.T) {
				runHistoricalStatusMigrationPhase(t, group, phase)
			})
		}
	}
}

func runHistoricalStatusMigrationPhase(t *testing.T, group bool, phase historicalStatusMigrationPhase) {
	t.Helper()
	fixture := newHistoricalInstallationMigrationFixture(t, false)
	if group {
		generationrecord.WriteGroup(t, fixture.store, fixture.predecessor)
	}
	fixture.pairFiles().Stop(t, fixture.component, fixture.options, fixture.predecessorClient)
	writeHistoricalStatusMigrationPhase(t, fixture, phase.progress)
	before := supervisorfixturepair.CapturePairFaultWitness(t, filepath.Dir(supervisorroot.ConfigPath(fixture.root)))
	starts := testfile.Read(t, fixture.daemonStartLog)
	config := testfile.Read(t, supervisorroot.ConfigPath(fixture.root))
	taskBefore := taskimage.Capture(t, fixture.root, fixture.req.TaskID)
	result := supervisorStatus(fixture.root, fixture.dependencies(), supervisorview.New("status"))
	control := result.response.SupervisorControl
	if result.code != 1 || control.NextAction != phase.wantAction || control.ReasonCode != phase.wantReason {
		t.Fatalf("journal phase lost status guidance: code=%d control=%+v err=%v", result.code, control, result.err)
	}
	// Admission retains generic transition guidance until migration observes
	// the predecessor; status can report the stopped historical generation.
	assertHistoricalStatusPhaseDispatch(t, fixture)
	supervisorfixturepair.AssertPairFaultWitness(t, filepath.Dir(supervisorroot.ConfigPath(fixture.root)), before)
	if !bytes.Equal(starts, testfile.Read(t, fixture.daemonStartLog)) {
		t.Fatal("phase observation or admission refusal started a daemon")
	}
	if !bytes.Equal(config, testfile.Read(t, supervisorroot.ConfigPath(fixture.root))) || !taskimage.Equal(taskBefore, taskimage.Capture(t, fixture.root, fixture.req.TaskID)) {
		t.Fatal("phase observation or admission refusal changed config or historical task bytes")
	}
}

func writeHistoricalStatusMigrationPhase(t *testing.T, fixture *historicalSupervisorFixture, record generationrecord.MigrationRecord) {
	t.Helper()
	successor := fixture.predecessor
	successor.ClientExecutable, successor.DaemonExecutable = fixture.clientB, fixture.daemonB
	successor.ExecutableIdentity = execidentity.ExecutableIdentityInstalledPathV1
	successor.ClientSHA256, successor.DaemonSHA256 = "", ""
	record.SchemaVersion = task.SchemaVersion
	record.Legacy = generationrecord.IdentityFor(fixture.predecessor)
	record.Successor = generationrecord.IdentityFor(successor)
	data, err := controlrecord.MarshalCanonical(record)
	if err != nil {
		t.Fatal(err)
	}
	if err = pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(context.Context) error {
		return os.WriteFile(filepath.Join(fixture.root, ".supervisor", "migration.json"), data, 0o600)
	}); err != nil {
		t.Fatal(err)
	}
	if pending, readErr := generationhistory.Pending(fixture.root); readErr != nil || !pending {
		t.Fatalf("journal phase did not pass canonical decoding: pending=%t err=%v", pending, readErr)
	}
}

func assertHistoricalStatusPhaseDispatch(t *testing.T, fixture *historicalSupervisorFixture) {
	t.Helper()
	var client *pueue.Client
	err := pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		var prepareErr error
		client, prepareErr = supervisorprivateadmission.PreparePrivateAdmissionTransition(ctx, fixture.dependencies().supervisorLookup(), fixture.store, fixture.options)
		return prepareErr
	})
	probefixture.SettleSupervisorProbeTestClient(t, client, err)
	if !errors.Is(err, queueprotocol.ErrPrivateSupervisorMigrationRequired) {
		t.Fatalf("recorded phase did not refuse admission with its canonical cause: %v", err)
	}
	response := controlresponse.New("dispatch")
	response.TaskRecord = "not_created"
	var output bytes.Buffer
	if writeErr := responsejson.WriteResponse(&output, "dispatch", &response, err); writeErr != nil {
		t.Fatal(writeErr)
	}
	failure := response.Failure
	if failure == nil || failure.Code != "supervisor_upgrade_required" || failure.NextAction != "run_supervisor_migrate" || failure.ReasonCode != "" || failure.RecoveryCommand == "" {
		t.Fatalf("canonical admission refusal lost public dispatch guidance: %+v: %s", failure, output.String())
	}
}

func TestHistoricalSupervisorStatusObservesDriftedSavedEndpoint(t *testing.T) {
	t.Parallel()
	fixture := newHistoricalInstallationMigrationFixture(t, false)
	prepareClosedHistoricalStatusFixture(t, fixture)
	configPath := supervisorroot.ConfigPath(fixture.root)
	original := prepareHistoricalStatusEndpointDrift(t, fixture)
	drifted := testfile.Read(t, configPath)
	taskBefore := taskimage.Capture(t, fixture.root, fixture.req.TaskID)
	before := supervisorfixturepair.CapturePairFaultWitness(t, filepath.Dir(configPath))
	commands := observePhaseStatusCommands(fixture)
	live := supervisorStatus(fixture.root, fixture.dependencies(), supervisorview.New("status"))
	assertReadyHistoricalSupervisorStatus(t, live, "run_supervisor_migrate")
	assertHistoricalStatusTemporaryConfigsClosed(t, commands())
	if err := os.WriteFile(configPath, original, 0o600); err != nil {
		t.Fatal(err)
	}
	fixture.pairFiles().Stop(t, fixture.component, fixture.options, fixture.predecessorClient)
	if !componentfixture.Closed(fixture.component.DaemonWaits()) {
		t.Fatal("predecessor shutdown did not join the actual A Wait")
	}
	if err := os.WriteFile(configPath, drifted, 0o600); err != nil {
		t.Fatal(err)
	}
	starts := testfile.Read(t, fixture.daemonStartLog)
	stopped := supervisorStatus(fixture.root, fixture.dependencies(), supervisorview.New("status"))
	assertStoppedHistoricalSupervisorStatus(t, stopped)
	assertHistoricalStatusTemporaryConfigsClosed(t, commands())
	supervisorfixturepair.AssertPairFaultWitness(t, filepath.Dir(configPath), before)
	if !bytes.Equal(starts, testfile.Read(t, fixture.daemonStartLog)) {
		t.Fatal("status started a daemon for endpoint inspection")
	}
	if !bytes.Equal(drifted, testfile.Read(t, configPath)) || !taskimage.Equal(taskBefore, taskimage.Capture(t, fixture.root, fixture.req.TaskID)) {
		t.Fatal("saved-endpoint observation changed config or historical task bytes")
	}
}

func prepareHistoricalStatusEndpointDrift(t *testing.T, fixture *historicalSupervisorFixture) []byte {
	t.Helper()
	configPath := supervisorroot.ConfigPath(fixture.root)
	original := testfile.Read(t, configPath)
	waits := fixture.component.DaemonWaits()
	t.Cleanup(func() {
		if !componentfixture.Closed(waits) {
			if err := os.WriteFile(configPath, original, 0o600); err != nil {
				t.Error(err)
			}
		}
	})
	if err := pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(context.Context) error {
		return os.WriteFile(configPath, retargetsocket.Config(t, original, fixture.predecessor), 0o600)
	}); err != nil {
		t.Fatal(err)
	}
	// B refuses status on every endpoint. Preserve the
	// full authored protocol: the predecessor's cleanup also uses B transport.
	const statusOverride = `#!/bin/sh
set -eu
if [ "$#" -ge 3 ] && [ "$3" = status ]; then
  exit 1
fi
`
	pid := filepath.Join(fixture.root, ".supervisor", "run", "pueue.pid")
	execfixture.WriteExecutable(t, fixture.clientB, statusOverride+historicalpair.Client("B", fixture.readyPath, pid, fixture.statusPath, fixture.commandLog))
	return original
}

func assertHistoricalStatusTemporaryConfigsClosed(t *testing.T, commands [][]string) {
	t.Helper()
	var found bool
	for _, command := range commands {
		if len(command) < 3 || command[1] != "-c" || !strings.HasPrefix(filepath.Base(command[2]), ".migration-pueue-") {
			continue
		}
		found = true
		if _, err := os.Stat(command[2]); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("saved-endpoint observation retained a temporary config: %v", err)
		}
	}
	if !found {
		t.Fatal("endpoint drift did not exercise staged saved-endpoint config")
	}
}

func TestHistoricalSupervisorStatusPreservesUnreadableMigrationJournal(t *testing.T) {
	t.Parallel()
	for _, group := range []bool{false, true} {
		t.Run(map[bool]string{false: "groupless", true: "group"}[group], func(t *testing.T) {
			fixture := newHistoricalInstallationMigrationFixture(t, false)
			if group {
				generationrecord.WriteGroup(t, fixture.store, fixture.predecessor)
			}
			fixture.pairFiles().Stop(t, fixture.component, fixture.options, fixture.predecessorClient)
			path := filepath.Join(fixture.root, ".supervisor", "migration.json")
			if err := os.WriteFile(path, []byte("{]"), 0o600); err != nil {
				t.Fatal(err)
			}
			before := supervisorfixturepair.CapturePairFaultWitness(t, filepath.Dir(path))
			result := supervisorStatus(fixture.root, fixture.dependencies(), supervisorview.New("status"))
			var syntax *json.SyntaxError
			control := result.response.SupervisorControl
			if result.code != 1 || control.NextAction != "stop_and_report" || control.ReasonCode == "historical_target_not_ready" || !errors.As(result.err, &syntax) {
				t.Fatalf("migration read fault became an unavailable historical endpoint: control=%+v err=%v", control, result.err)
			}
			supervisorfixturepair.AssertPairFaultWitness(t, filepath.Dir(path), before)
		})
	}
}

func TestPublicSupervisorStatusSchedulingFaultPreservesStopGuidance(t *testing.T) {
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	preparePrivateMaintenanceStatusObservation(t, fixture)
	historicalqueue.Ended(t, fixture.statusPath, fixture.req, fixture.receipt.NumericTaskID)
	settlementcase.RecordLifetime(t, fixture.td, nil)
	deps := fixture.dependencies()
	deps.InitialSupervisorExecutable = fixture.clientA
	before := rootstatus.Snapshot(t, fixture.root)
	healthy := supervisorStatus(fixture.root, deps, supervisorview.New("status"))
	assertDatedStatusClosureBlocker(t, healthy.response.SupervisorControl, fixture.req.TaskID)
	if healthy.code != 0 || healthy.err != nil || healthy.response.SupervisorControl.NextAction != "human_review_task" {
		t.Fatalf("healthy closure-only assessment became an operational failure: code=%d control=%+v err=%v", healthy.code, healthy.response.SupervisorControl, healthy.err)
	}
	rootstatus.RequireUnchanged(t, fixture.root, before)

	scheduling := filepath.Join(fixture.root, ".supervisor", "ordinary-scheduling.json")
	if err := os.WriteFile(scheduling, []byte(`{"schema_version":`), 0o600); err != nil {
		t.Fatal(err)
	}
	before = rootstatus.Snapshot(t, fixture.root)
	failed := supervisorStatus(fixture.root, deps, supervisorview.New("status"))
	control := failed.response.SupervisorControl
	if failed.code != 1 || !errors.Is(failed.err, queueprotocol.ErrBinding) || control.NextAction != "stop_and_report" {
		t.Errorf("later scheduling fault lost fail-stop guidance: code=%d control=%+v err=%v", failed.code, control, failed.err)
	}
	assertDatedStatusClosureBlocker(t, control, fixture.req.TaskID)
	rootstatus.RequireUnchanged(t, fixture.root, before)
}

func assertDatedStatusClosureBlocker(t *testing.T, control *controlresponse.SupervisorControl, taskID string) {
	t.Helper()
	if control.ObservedAt == "" || control.ActiveWork != "none" || control.MigrationReadiness != "blocked" || control.FirstBlocker == nil || control.FirstBlocker.TaskID != taskID || control.FirstBlocker.ReasonCode != "lifetime_closure_unproven" {
		t.Errorf("scheduling fault lost or changed the earlier dated closure blocker: %+v", control)
	}
}

// Completed private history is validated DATA. The component owns only the
// current script daemon; no historical process birth or closure is claimed.
func TestUnpreparedSupervisorStatusNamesRequiredInspectionMigration(t *testing.T) {
	for _, earlierEdge := range []bool{false, true} {
		name := "initial inspection head"
		if earlierEdge {
			name = "previously migrated inspection head"
		}
		t.Run(name, func(t *testing.T) {
			fixture := newUnpreparedSupervisorStatusFixture(t)
			legacy := seedUnpreparedSupervisorStatusHead(t, fixture, earlierEdge)
			assertUnpreparedSupervisorStatusConsumers(t, fixture, legacy)
			deps := fixture.dependencies()
			deps.InitialSupervisorExecutable = fixture.clientA
			before := rootstatus.Snapshot(t, fixture.root)
			result := supervisorStatus(fixture.root, deps, supervisorview.New("status"))
			control := result.response.SupervisorControl
			if result.code != 0 || result.err != nil || control.State != "legacy_present" || control.NextAction != "run_supervisor_migrate" || control.MigrationPhase != "" {
				t.Errorf("status concealed the same required inspection migration: code=%d control=%+v err=%v", result.code, control, result.err)
			}
			if control.ObservedAt == "" || control.MigrationReadiness != "clear" || control.ActiveWork != "none" || control.FirstBlocker != nil {
				t.Errorf("status lost its actual empty-queue maintenance observation: %+v", control)
			}
			rootstatus.RequireUnchanged(t, fixture.root, before)
			completeUnpreparedSupervisorStatusMigration(t, fixture, deps)
		})
	}
}

func TestUnpreparedSupervisorStatusKeepsExactPreparedEdgeReadOnly(t *testing.T) {
	fixture := newUnpreparedSupervisorStatusFixture(t)
	legacy := seedUnpreparedSupervisorStatusHead(t, fixture, false)
	if err := inspectiongroup.PrepareGroupMigration(t.Context(), fixture.store, supervisorgeneration.InspectionGroup(fixture.store.RootID, legacy), supervisorgeneration.InspectionGroup(fixture.store.RootID, fixture.current.Binding())); err != nil {
		t.Fatal(err)
	}
	deps := fixture.dependencies()
	deps.InitialSupervisorExecutable = fixture.clientA
	before := rootstatus.Snapshot(t, fixture.root)
	result := supervisorStatus(fixture.root, deps, supervisorview.New("status"))
	control := result.response.SupervisorControl
	if result.code != 0 || result.err != nil || control.State != "legacy_present" || control.NextAction != "run_supervisor_migrate" || control.MigrationPhase != "" {
		t.Errorf("status treated preparation as completed routing: code=%d control=%+v err=%v", result.code, control, result.err)
	}
	rootstatus.RequireUnchanged(t, fixture.root, before)
	completeUnpreparedSupervisorStatusMigration(t, fixture, deps)
}

func newUnpreparedSupervisorStatusFixture(t *testing.T) *historicalSupervisorFixture {
	t.Helper()
	fixture := newHistoricalSupervisorFixturePaths(t)
	prepareHistoricalSupervisorExecutables(t, fixture)
	fixture.options = historicalpair.Options()
	bindHistoricalSupervisorFixture(t, fixture)
	status := `{"tasks":{},"groups":{"default":{"status":"Running","parallel_tasks":0},"delegation-inspection-` + fixture.store.RootID + `":{"status":"Running","parallel_tasks":1}}}`
	if err := os.WriteFile(fixture.statusPath, []byte(status), 0o600); err != nil {
		t.Fatal(err)
	}
	preparePrivateMaintenanceStatusObservation(t, fixture)
	ids, err := fixture.store.TaskIDs(t.Context())
	if err != nil || len(ids) != 0 {
		t.Fatalf("status fixture unexpectedly owns task metadata: ids=%v err=%v", ids, err)
	}
	return fixture
}

func seedUnpreparedSupervisorStatusHead(t *testing.T, fixture *historicalSupervisorFixture, earlierEdge bool) supervisorref.SupervisorRef {
	t.Helper()
	current := fixture.current.Binding()
	legacy := current
	legacy.ConfigDigest = taskdigest.ComputeSHA256([]byte("completed private predecessor config"))
	legacy.ResolvedConfigSHA256 = taskdigest.ComputeSHA256([]byte("completed private predecessor resolved config"))
	generationrecord.WriteHistory(t, fixture.store, legacy, current)
	if earlierEdge {
		original := legacy
		original.ConfigDigest = taskdigest.ComputeSHA256([]byte("earlier completed inspection config"))
		generationrecord.WriteGroup(t, fixture.store, original)
		groupmigration.Publish(t, fixture.store, supervisorgeneration.InspectionGroup(fixture.store.RootID, original), supervisorgeneration.InspectionGroup(fixture.store.RootID, legacy))
	} else {
		generationrecord.WriteGroup(t, fixture.store, legacy)
	}
	resolved, err := generationrecord.Resolve(t, fixture.store, legacy)
	if err != nil || !resolved.PrivateAuthority || !resolved.GroupCleanupDue || resolved.Active != current || resolved.GroupMigrated != earlierEdge {
		t.Fatalf("fixture lacks the exact stale inspection boundary: resolution=%+v err=%v", resolved, err)
	}
	prepared, err := inspectiongroup.PreparedGroupMigrationSuccessors(t.Context(), fixture.store)
	if err != nil || len(prepared) != 0 {
		t.Fatalf("fixture already prepared a current inspection target: prepared=%v err=%v", prepared, err)
	}
	return legacy
}

func assertUnpreparedSupervisorStatusConsumers(t *testing.T, fixture *historicalSupervisorFixture, legacy supervisorref.SupervisorRef) {
	t.Helper()
	before := rootstatus.Snapshot(t, fixture.root)
	err := pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		ready, validateErr := supervisorcontinuation.RevalidateContinuationSuccessor(ctx, fixture.root, legacy, func(openContext context.Context, root string) (*taskdir.Store, error) {
			return taskdir.OpenExistingStoreMetadataContext(openContext, root, predicate.Default())
		})
		if ready != (supervisorref.SupervisorRef{}) {
			t.Error("unprepared continuation returned a ready successor")
		}
		return validateErr
	})
	if !errors.Is(err, grouprecord.ErrGroupMigrationRequired) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("continuation did not retain its honest migration refusal: %v", err)
	}
	err = supervisorgroup.EnsureInspectionGroupWithMigrationContext(t.Context(), fixture.store, fixture.current, 10*time.Second, false)
	if !errors.Is(err, grouprecord.ErrGroupMigrationRequired) || errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("inspection admission did not retain its honest migration refusal: %v", err)
	}
	rootstatus.RequireUnchanged(t, fixture.root, before)
}

func completeUnpreparedSupervisorStatusMigration(t *testing.T, fixture *historicalSupervisorFixture, deps Dependencies) {
	t.Helper()
	history := filepath.Join(fixture.root, ".supervisor", "migration-history.json")
	privateBefore := testfile.Read(t, history)
	starts := testfile.Read(t, fixture.daemonStartLog)
	result := supervisorMigrate(fixture.root, withSupervisorProbeRouting(t, deps, fixture.component), supervisorview.New("migrate"))
	if result.code != 0 || result.err != nil || result.response.SupervisorControl.State != "migrated" {
		t.Fatalf("explicit migration could not complete its inspection edge: code=%d control=%+v err=%v", result.code, result.response.SupervisorControl, result.err)
	}
	head, migrated, err := inspectiongroup.ReadGroupHead(t.Context(), fixture.store)
	if err != nil || !migrated || head.Supervisor != fixture.current.Binding() {
		t.Fatalf("explicit migration did not publish the current inspection head: head=%+v migrated=%t err=%v", head, migrated, err)
	}
	if !bytes.Equal(privateBefore, testfile.Read(t, history)) || !bytes.Equal(starts, testfile.Read(t, fixture.daemonStartLog)) {
		t.Fatal("inspection-only completion repeated the private migration or daemon Start")
	}
	before := rootstatus.Snapshot(t, fixture.root)
	status := supervisorStatus(fixture.root, deps, supervisorview.New("status"))
	if status.code != 0 || status.err != nil || status.response.SupervisorControl.State != "migrated" || status.response.SupervisorControl.NextAction != "none" {
		t.Fatalf("current completed inspection head still required migration: code=%d control=%+v err=%v", status.code, status.response.SupervisorControl, status.err)
	}
	rootstatus.RequireUnchanged(t, fixture.root, before)
	assertCompletedSupervisorStatusConsumers(t, fixture)
	if !bytes.Equal(privateBefore, testfile.Read(t, history)) || !bytes.Equal(starts, testfile.Read(t, fixture.daemonStartLog)) {
		t.Fatal("completed shared consumers repeated the private migration or daemon Start")
	}
}

func assertCompletedSupervisorStatusConsumers(t *testing.T, fixture *historicalSupervisorFixture) {
	t.Helper()
	err := pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(ctx context.Context) error {
		ready, validateErr := supervisorcontinuation.RevalidateContinuationSuccessor(ctx, fixture.root, fixture.current.Binding(), func(openContext context.Context, root string) (*taskdir.Store, error) {
			return taskdir.OpenExistingStoreMetadataContext(openContext, root, predicate.Default())
		})
		if ready != fixture.current.Binding() {
			t.Error("completed continuation did not return the current successor")
		}
		return validateErr
	})
	if err != nil {
		t.Fatalf("completed inspection edge still refused continuation: %v", err)
	}
	if err = supervisorgroup.EnsureInspectionGroupWithMigrationContext(t.Context(), fixture.store, fixture.current, 10*time.Second, false); err != nil {
		t.Fatalf("completed inspection edge still refused serial admission: %v", err)
	}
}

func TestUnpreparedSupervisorStatusPreservesMaintenanceAndFaultGuidance(t *testing.T) {
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	preparePrivateMaintenanceStatusObservation(t, fixture)
	historicalqueue.Ended(t, fixture.statusPath, fixture.req, fixture.receipt.NumericTaskID)
	settlementcase.RecordLifetime(t, fixture.td, nil)
	seedUnpreparedSupervisorStatusHead(t, fixture, false)
	deps := fixture.dependencies()
	deps.InitialSupervisorExecutable = fixture.clientA
	before := rootstatus.Snapshot(t, fixture.root)
	healthy := supervisorStatus(fixture.root, deps, supervisorview.New("status"))
	assertDatedStatusClosureBlocker(t, healthy.response.SupervisorControl, fixture.req.TaskID)
	if healthy.code != 0 || healthy.err != nil || healthy.response.SupervisorControl.NextAction != "human_review_task" {
		t.Fatalf("inspection repair advice displaced the actual maintenance blocker: code=%d control=%+v err=%v", healthy.code, healthy.response.SupervisorControl, healthy.err)
	}
	rootstatus.RequireUnchanged(t, fixture.root, before)
	if err := os.WriteFile(filepath.Join(fixture.root, ".supervisor", "ordinary-scheduling.json"), []byte(`{"schema_version":`), 0o600); err != nil {
		t.Fatal(err)
	}
	before = rootstatus.Snapshot(t, fixture.root)
	failed := supervisorStatus(fixture.root, deps, supervisorview.New("status"))
	assertDatedStatusClosureBlocker(t, failed.response.SupervisorControl, fixture.req.TaskID)
	if failed.code != 1 || !errors.Is(failed.err, queueprotocol.ErrBinding) || failed.response.SupervisorControl.NextAction != "stop_and_report" {
		t.Fatalf("inspection repair advice concealed a later scheduling fault: code=%d control=%+v err=%v", failed.code, failed.response.SupervisorControl, failed.err)
	}
	rootstatus.RequireUnchanged(t, fixture.root, before)
}

// Current CCR candidates carry a native route projection and use the serial
// inspection path. This is the actual admission boundary called by dispatch;
// the isolated provider must never execute while that group needs migration.
func TestUnpreparedSupervisorStatusHasCurrentCCRAdmissionConsumer(t *testing.T) {
	fixture := newUnpreparedSupervisorStatusFixture(t)
	seedUnpreparedSupervisorStatusHead(t, fixture, false)
	base := filepath.Dir(fixture.root)
	providerPath := filepath.Join(base, "provider-bin", "ccr")
	invoked := filepath.Join(base, "provider-invoked")
	execfixture.WriteExecutable(t, providerPath, "#!/bin/sh\nprintf invoked >> "+shellword.Quote(invoked)+"\nexit 97\n")
	request, err := admissionrequest.BuildRequest(fixture.store.RootID, strings.Repeat("e", 32), ccrcontract.Provider, filepath.Join(base, "workspace"), taskrequest.TaskConfig{Model: "recorded-alias", Permission: "read-only", Budget: "1m0s"}, []byte("inspection migration probe"), nil)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := ccr.PrepareCandidate(request, []string{"HOME=" + base, "PATH=" + filepath.Dir(providerPath) + ":/usr/bin:/bin"})
	if err != nil || candidate.Inspection == nil || candidate.Inspection.RuntimeOnly() || candidate.Admit != nil {
		t.Fatalf("current CCR did not select its serial admission contract: err=%v", err)
	}
	before := rootstatus.Snapshot(t, fixture.root)
	facts, _, inspectErr := admissioninspect.InspectProviderContext(t.Context(), admissioninspect.InspectionOptions{ReportStageCleanup: admissionstagefixture.DiscardStageCleanup, Runner: fixture.runner, RunnerOwnership: metarecord.RunnerOwnershipCustom}, fixture.store, request, candidate, fixture.current, false)
	if !errors.Is(inspectErr, grouprecord.ErrGroupMigrationRequired) || errors.Is(inspectErr, task.ErrEvidenceFault) || facts != nil {
		t.Fatalf("current CCR admission did not require the same inspection migration: facts=%s err=%v", facts, inspectErr)
	}
	failure := dispatchfailure.Classify(admissionfailure.WithStage("inspect-provider", inspectErr), "not_created")
	if failure.Code != "supervisor_upgrade_required" || failure.NextAction != "run_supervisor_migrate" || failure.RecoveryCommand != "delegate supervisor migrate --root <same-state-root> --json" {
		t.Fatalf("current CCR admission lost its existing dispatch repair guidance: %+v", failure)
	}
	if _, statErr := os.Stat(invoked); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("unprepared group launched the provider: %v", statErr)
	}
	rootstatus.RequireUnchanged(t, fixture.root, before)
}
