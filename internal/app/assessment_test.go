package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/retargetsocket"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/settlementcase"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskimage"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/savedqueue"
	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	supervisorscheduling "github.com/hishamkaram/delegation-layer/internal/supervisor/scheduling"
	supervisortimeout "github.com/hishamkaram/delegation-layer/internal/supervisor/timeout"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"

	"github.com/hishamkaram/delegation-layer/internal/app/migrationqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/queuecleanup"
	maintenanceattribution "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/attribution"
	maintenancediagnostic "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/diagnostic"
	maintenanceguidance "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/guidance"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisormigration"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorstatus"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisortransition"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rootstatus"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	"github.com/hishamkaram/delegation-layer/internal/pueue/generationhistory"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/budgetfixture"
)

func TestSupervisorUnknownQueueStateIsNotObservedActivity(t *testing.T) {
	if got := supervisormaintenance.QueueActivity(queuestatus.QueueSnapshot{Jobs: []queuestatus.Job{{ID: 7, State: queueprotocol.StateUnknown}}}.Jobs); got != "unknown" {
		t.Fatalf("unknown queue state reported as observed activity: %q", got)
	}
}

func TestSupervisorClosureBlockerDoesNotInventActiveWork(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	td, _ := lifecyclefixture.NewAppTaskInStoreWithSupervisorConfig(t, store, "cccccccccccccccccccccccccccccccc", false, nil, supervisorroot.ConfigPath(store.Root))
	meta := budgetfixture.PrepareAppBudgetRecords(t, td)
	label := "delegate:" + store.RootID + ":" + td.TaskID
	job := queuestatus.Job{ID: 7, Label: &label, State: queueprotocol.StateEnded, Group: "default"}
	// Production migration invokes this policy under the actual bootstrap EX.
	// Model that prerequisite; the observer itself never creates a lease inode.
	cause := pueue.WithBootstrapLockContext(t.Context(), store.Root, func(locked context.Context) error {
		return migrationqueue.Authorize(locked, store.Root, meta.SupervisorConfig, []queuestatus.Job{job})
	})
	if !errors.Is(cause, grouprecord.ErrGroupMigrationBusy) {
		t.Fatalf("fixture has no closure-only busy refusal: %v", cause)
	}
	result := commandOutcome(supervisormigration.Failure(supervisorview.New("migrate"), cause))
	control := result.response.SupervisorControl
	if control.ActiveWork != "none" || control.NextAction != "human_review_task" {
		t.Fatalf("closure-only refusal invented active work: %+v", control)
	}
	encoded, err := json.Marshal(control)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["migration_readiness"]) != `"blocked"` {
		t.Fatalf("readiness not blocked: %s", encoded)
	}
	var blocker struct {
		TaskID     string `json:"task_id"`
		ReasonCode string `json:"reason_code"`
	}
	if err = json.Unmarshal(fields["first_blocker"], &blocker); err != nil {
		t.Fatal(err)
	}
	if blocker.TaskID != td.TaskID || blocker.ReasonCode != "lifetime_closure_unproven" {
		t.Fatalf("missing exact blocker: %s", encoded)
	}
}

func TestSupervisorStatusAndMigrationNameSameClosureBlocker(t *testing.T) {
	fixture := newPublishedConfigDriftFixture(t)
	historicalqueue.Ended(t, fixture.statusPath, fixture.req, fixture.receipt.NumericTaskID)
	deps := withSupervisorProbeRouting(t, fixture.dependencies(), fixture.component)
	before := taskimage.Capture(t, fixture.root, fixture.req.TaskID)
	status := supervisorStatus(fixture.root, deps, supervisorview.New("status"))
	assertSupervisorClosureDiagnostic(t, status, fixture.req.TaskID)
	if status.code != 0 || status.err != nil {
		t.Fatalf("passive status failed: code=%d err=%v", status.code, status.err)
	}
	if after := taskimage.Capture(t, fixture.root, fixture.req.TaskID); !taskimage.Equal(before, after) {
		t.Fatal("status repaired or changed task evidence")
	}
	migration := supervisorMigrate(fixture.root, deps, supervisorview.New("migrate"))
	assertSupervisorClosureDiagnostic(t, migration, fixture.req.TaskID)
	if migration.code != 1 || migration.err == nil || migration.response.SupervisorControl.DiagnosticSnapshotAt == "" {
		t.Fatalf("migration lost refusal or later snapshot: control=%+v err=%v", migration.response.SupervisorControl, migration.err)
	}
	if after := taskimage.Capture(t, fixture.root, fixture.req.TaskID); !taskimage.Equal(before, after) {
		t.Fatal("refused migration changed task evidence")
	}
}

func assertSupervisorClosureDiagnostic(t *testing.T, result commandResult, taskID string) {
	t.Helper()
	control := result.response.SupervisorControl
	if control.ActiveWork != "none" || control.MigrationReadiness != "blocked" || control.NextAction != "human_review_task" || control.FirstBlocker == nil || control.FirstBlocker.TaskID != taskID || control.FirstBlocker.ReasonCode != "lifetime_closure_unproven" {
		t.Fatalf("closure diagnostic disagrees: control=%+v blocker=%+v err=%v", control, control.FirstBlocker, result.err)
	}
}

func TestSupervisorMigrationJoinedFaultRetainsStopGuidance(t *testing.T) {
	blocker := &supervisormaintenance.MaintenanceBlocker{Kind: "task", TaskID: "cccccccccccccccccccccccccccccccc", ReasonCode: "lifetime_closure_unproven", NextAction: "human_review_task"}
	pending := &supervisormaintenance.MaintenanceError{Assessment: supervisormaintenance.MaintenanceAssessment{Readiness: "blocked", ActiveWork: "none", FirstBlocker: blocker}, Cause: grouprecord.ErrGroupMigrationBusy}
	result := commandOutcome(supervisormigration.Failure(supervisorview.New("migrate"), errors.Join(pending, os.ErrPermission)))
	maintenanceguidance.ApplyGuidance(result.response.SupervisorControl)
	control := result.response.SupervisorControl
	if control.ActiveWork != "none" || control.MigrationReadiness != "unknown" || control.NextAction != "stop_and_report" || control.FirstBlocker == nil || control.FirstBlocker.NextAction != "stop_and_report" || !errors.Is(result.err, os.ErrPermission) {
		t.Fatalf("joined fault hidden: control=%+v blocker=%+v err=%v", control, control.FirstBlocker, result.err)
	}
}

func TestSupervisorLaterDiagnosticFaultOverridesOldBusyGuidance(t *testing.T) {
	original := pueue.ErrPrivateSupervisorMigrationBusy
	report := infrapreparation.ManualMigrationReport{State: infrapreparation.ManualMigrationBlocked, Legacy: infrapreparation.ManualMigrationLegacyUnknown, Active: infrapreparation.ManualMigrationActivePresent}
	result := commandOutcome(supervisormigration.Project(supervisorview.New("migrate"), report, original))
	response := supervisorview.New("status")
	response.SupervisorControl.ObservedAt = "2026-11-15T00:00:00Z"
	response.SupervisorControl.FirstBlocker = &supervisormaintenance.MaintenanceBlocker{Kind: "evidence", ReasonCode: "evidence_unreadable", NextAction: "stop_and_report"}
	got := result
	got.err = supervisortransition.FinishDiagnostic(result.response.SupervisorControl, result.err, response.SupervisorControl, os.ErrPermission, original)
	control := got.response.SupervisorControl
	if control.NextAction != "stop_and_report" || control.MigrationReadiness != "unknown" || control.DiagnosticSnapshotAt == "" || !errors.Is(got.err, original) || !errors.Is(got.err, os.ErrPermission) {
		t.Fatalf("later fault was hidden by old busy: %+v %v", control, got.err)
	}
}

func TestSupervisorDiagnosticCorruptBindingIsNotAbsence(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	directory := filepath.Dir(supervisorroot.ConfigPath(store.Root))
	if err := os.MkdirAll(directory, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(directory, "supervisor.identity.json"), []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	result := commandOutcome(maintenancediagnostic.Diagnostic(t.Context(), store, Dependencies{}.supervisorLookup, pueue.Options{}))
	if result.code != 1 || !errors.Is(result.err, queueprotocol.ErrBinding) || errors.Is(result.err, pueue.ErrPrivateSupervisorNotInitialized) || result.response.SupervisorControl.NextAction != "stop_and_report" {
		t.Fatalf("corrupt existing binding became absence: control=%+v err=%v", result.response.SupervisorControl, result.err)
	}
}

func TestPublicSupervisorStatusQualifiesSettledMaintenanceBinding(t *testing.T) {
	for _, scenario := range []string{"valid settlement", "corrupt settlement", "different ended row", "corrupt canonical", "missing canonical", "settled logical drift"} {
		t.Run(scenario, func(t *testing.T) {
			fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
			preparePrivateMaintenanceStatusObservation(t, fixture)
			historicalqueue.Ended(t, fixture.statusPath, fixture.req, fixture.receipt.NumericTaskID)
			settlementcase.RecordLifetime(t, fixture.td, nil)
			settlementcase.Confirm(t, fixture.td)
			if _, err := os.Lstat(filepath.Join(fixture.root, "inspection-group")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("fixture did not exercise the no-group status path: %v", err)
			}
			binding, found, err := bindingrecord.Read(fixture.root)
			if err != nil || !found || binding.DaemonExecutable == "" {
				t.Fatalf("fixture lacks a full canonical supervisor binding: %+v %v", binding, err)
			}
			prepareMaintenanceBindingDamage(t, fixture, scenario)
			before := rootstatus.Snapshot(t, fixture.root)
			deps := fixture.dependencies()
			deps.InitialSupervisorExecutable = fixture.clientA
			result := supervisorStatus(fixture.root, deps, supervisorview.New("status"))
			assertSettledMaintenanceBindingStatus(t, result, scenario == "valid settlement")
			if scenario == "corrupt canonical" && !errors.Is(result.err, queueprotocol.ErrBinding) {
				t.Fatalf("canonical read fault was dropped: %v", result.err)
			}
			rootstatus.RequireUnchanged(t, fixture.root, before)
			evidence, err := lifetimeread.LoadEvidence(t.Context(), fixture.td)
			settlementcase.Require(t, err)
			closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
			if err != nil || closure.Closed() {
				t.Fatalf("status fabricated native task closure: %+v %v", closure, err)
			}
		})
	}
}

func preparePrivateMaintenanceStatusObservation(t *testing.T, fixture *historicalSupervisorFixture) {
	t.Helper()
	var witnesses []maintenanceDaemonWitness
	for _, wait := range fixture.component.DaemonWaits() {
		process, err := processwatch.ObserveProcess(wait.PID())
		if err != nil {
			t.Fatal(err)
		}
		witnesses = append(witnesses, maintenanceDaemonWitness{wait: wait, process: process})
		t.Logf("owned mock daemon root=%s pid=%d start=%s", fixture.root, wait.PID(), process.StartToken())
	}
	fixture.component.ObserveEndpoint(t, fixture.predecessor.Endpoint, func() { assertMaintenanceDaemonClosure(t, witnesses) })
	if err := pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(context.Context) error {
		return pueue.EnsurePrivateTaskObservationWithBootstrapLock(fixture.root)
	}); err != nil {
		t.Fatal(err)
	}
}

type maintenanceDaemonWitness struct {
	wait    componentfixture.DaemonWait
	process processidentity.ProcessRef
}

func assertMaintenanceDaemonClosure(t *testing.T, witnesses []maintenanceDaemonWitness) {
	t.Helper()
	for _, witness := range witnesses {
		joined := false
		select {
		case <-witness.wait.Done():
			joined = true
		default:
		}
		present, err := processwatch.ProcessPresent(witness.process)
		t.Logf("owned mock daemon pid=%d start=%s native_wait_joined=%t present=%t err=%v", witness.wait.PID(), witness.process.StartToken(), joined, present, err)
		if !joined || present || err != nil {
			t.Error("owned mock daemon closure remains unverified")
		}
	}
}

func assertSettledMaintenanceBindingStatus(t *testing.T, result commandResult, valid bool) {
	t.Helper()
	control := result.response.SupervisorControl
	if !valid {
		if result.code == 0 && control.MigrationReadiness == "clear" {
			t.Fatalf("invalid settlement evidence authorized maintenance: control=%+v", control)
		}
		return
	}
	if result.code != 0 || result.err != nil || control.MigrationReadiness != "clear" || control.FirstBlocker != nil || control.ActiveWork != "none" || control.NextAction != "none" {
		t.Fatalf("qualified settled row became a false maintenance blocker: code=%d control=%+v err=%v", result.code, control, result.err)
	}
}

func prepareMaintenanceBindingDamage(t *testing.T, fixture *historicalSupervisorFixture, scenario string) {
	t.Helper()
	switch scenario {
	case "valid settlement":
	case "corrupt settlement":
		if err := os.WriteFile(filepath.Join(fixture.td.Dir, "operator-disposition.json"), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
	case "different ended row":
		savedqueue.Write(t, fixture.statusPath, "delegate:"+fixture.store.RootID+":"+strings.Repeat("9", 32), queueprotocol.StateEnded)
	case "corrupt canonical", "missing canonical":
		path := filepath.Join(fixture.root, ".supervisor", "supervisor.identity.json")
		original := testfile.Read(t, path)
		t.Cleanup(func() {
			if err := os.WriteFile(path, original, 0o600); err != nil {
				t.Error(err)
			}
		})
		if scenario == "missing canonical" {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		} else if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
	case "settled logical drift":
		config := supervisorroot.ConfigPath(fixture.root)
		original := testfile.Read(t, config)
		t.Cleanup(func() {
			if err := os.WriteFile(config, original, 0o600); err != nil {
				t.Error(err)
			}
		})
		if err := pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(context.Context) error {
			return os.WriteFile(config, retargetsocket.Config(t, original, fixture.predecessor), 0o600)
		}); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("unsupported maintenance binding fixture %q", scenario)
	}
}

func TestSupervisorMaintenanceBindingRetargetBeforeAssessmentFailsClosed(t *testing.T) {
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	preparePrivateMaintenanceStatusObservation(t, fixture)
	historicalqueue.Ended(t, fixture.statusPath, fixture.req, fixture.receipt.NumericTaskID)
	settlementcase.RecordLifetime(t, fixture.td, nil)
	settlementcase.Confirm(t, fixture.td)
	deps := fixture.dependencies()
	deps.InitialSupervisorExecutable = fixture.clientA
	current, err := supervisorstatus.Current(t.Context(), fixture.root, deps.supervisorLookup, supervisorControlOptions(deps))
	fixture.component.OwnClient(current, err)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := current.Snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	attributed, err := maintenanceattribution.Binding(fixture.root, current.Binding())
	if err != nil || attributed != fixture.predecessor {
		t.Fatalf("canonical attribution did not retain the full published reference: %+v %v", attributed, err)
	}
	// A deterministic canonical DATA interleaving, not a native daemon handoff:
	// retarget after the public reader and before the actual leased assessor.
	retarget := fixture.predecessor
	retarget.ClientExecutable, retarget.DaemonExecutable = fixture.clientB, fixture.daemonB
	retargetMaintenanceGeneration(t, fixture, retarget)
	complete, err := generationhistory.Complete(fixture.root, retarget)
	if err != nil || !complete {
		t.Fatalf("retarget fixture is not a coherent canonical generation: %t %v", complete, err)
	}
	before := rootstatus.Snapshot(t, fixture.root)
	assessment, err := queuecleanup.New().AssessMaintenance(t.Context(), fixture.store, attributed, snapshot.Jobs)
	if !errors.Is(err, taskfault.ErrIdentityMismatch) || assessment.Readiness == "clear" {
		t.Fatalf("stale attributed generation cleared maintenance: %+v %v", assessment, err)
	}
	rootstatus.RequireUnchanged(t, fixture.root, before)
}

func retargetMaintenanceGeneration(t *testing.T, fixture *historicalSupervisorFixture, binding supervisorref.SupervisorRef) {
	t.Helper()
	base := filepath.Join(fixture.root, ".supervisor")
	publicationPath, daemonPath := filepath.Join(base, "supervisor.identity.json"), filepath.Join(base, "daemon.identity.json")
	publicationBefore, daemonBefore := testfile.Read(t, publicationPath), testfile.Read(t, daemonPath)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), componentfixture.CleanupTimeout)
		defer cancel()
		if err := pueue.WithBootstrapLockContext(ctx, fixture.root, func(context.Context) error {
			return errors.Join(os.WriteFile(publicationPath, publicationBefore, 0o600), os.WriteFile(daemonPath, daemonBefore, 0o600))
		}); err != nil {
			t.Error(err)
		}
	})
	publication, err := controlrecord.MarshalCanonical(struct {
		SchemaVersion int                         `json:"schema_version"`
		Binding       supervisorref.SupervisorRef `json:"binding"`
	}{task.SchemaVersion, binding})
	if err != nil {
		t.Fatal(err)
	}
	daemon, err := controlrecord.MarshalCanonical(generationrecord.DaemonIdentity{
		Executable: binding.DaemonExecutable, ExecutableIdentity: binding.ExecutableIdentity,
		ConfigPath: binding.ConfigPath, ConfigDigest: binding.ConfigDigest,
		ResolvedConfigSHA256: binding.ResolvedConfigSHA256, Endpoint: binding.Endpoint,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(context.Context) error {
		return errors.Join(os.WriteFile(publicationPath, publication, 0o600), os.WriteFile(daemonPath, daemon, 0o600))
	}); err != nil {
		t.Fatal(err)
	}
}

func TestPublicSupervisorStatusMaintenanceBindingPreservesLogicalDrift(t *testing.T) {
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	config := supervisorroot.ConfigPath(fixture.root)
	original := testfile.Read(t, config)
	t.Cleanup(func() {
		if err := os.WriteFile(config, original, 0o600); err != nil {
			t.Error(err)
		}
	})
	if err := pueue.WithBootstrapLockContext(t.Context(), fixture.root, func(context.Context) error {
		return os.WriteFile(config, retargetsocket.Config(t, original, fixture.predecessor), 0o600)
	}); err != nil {
		t.Fatal(err)
	}
	before := rootstatus.Snapshot(t, fixture.root)
	deps := fixture.dependencies()
	deps.InitialSupervisorExecutable = fixture.clientA
	result := supervisorStatus(fixture.root, deps, supervisorview.New("status"))
	control := result.response.SupervisorControl
	if result.code != 0 || result.err != nil || control.State != "legacy_present" || control.ActiveWork != "present" || control.NextAction != "wait_for_legacy_work" {
		t.Fatalf("binding qualification hid logical configuration drift: code=%d control=%+v err=%v", result.code, control, result.err)
	}
	rootstatus.RequireUnchanged(t, fixture.root, before)
}

func TestPublicSupervisorStatusSettledMaintenanceSurvivesDeletedRecordedPair(t *testing.T) {
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	preparePrivateMaintenanceStatusObservation(t, fixture)
	historicalqueue.Ended(t, fixture.statusPath, fixture.req, fixture.receipt.NumericTaskID)
	settlementcase.RecordLifetime(t, fixture.td, nil)
	settlementcase.Confirm(t, fixture.td)
	options := componentfixture.PublicationOptions(t, fixture.root, fixture.component, fixture.options)
	options.RuntimeClientExecutable = fixture.clientB
	cleanup, err := pueue.NewClient(fixture.predecessor, options)
	fixture.component.OwnClient(cleanup, err)
	if err != nil {
		t.Fatal(err)
	}
	// Give the existing actual Wait a surviving shutdown transport before
	// removing either selected fixture executable.
	fixture.component.OwnDaemonClients(cleanup, 0)
	if err = errors.Join(os.Remove(fixture.clientA), os.Remove(fixture.daemonA)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := supervisortimeout.ControlContextWithParent(t.Context(), options)
	defer cancel()
	runtime, err := pueue.ProbeSavedPrivateCompatible(ctx, fixture.root, fixture.predecessor, options, func(context.Context) (string, string, error) {
		return fixture.clientB, fixture.daemonB, nil
	})
	fixture.component.OwnClient(runtime, err)
	if err != nil || runtime == nil {
		t.Fatalf("fixture has no compatible live transport after package removal: %v", err)
	}
	if err = supervisorscheduling.EnsureAdmissionSchedulingContext(ctx, fixture.root, runtime); err != nil {
		t.Fatal(err)
	}
	before := rootstatus.Snapshot(t, fixture.root)
	deps := fixture.dependencies()
	result := supervisorStatus(fixture.root, deps, supervisorview.New("status"))
	control := result.response.SupervisorControl
	if result.code != 0 || result.err != nil || control.MigrationReadiness != "clear" || control.FirstBlocker != nil || control.ActiveWork != "none" {
		t.Fatalf("deleted recorded pair hid valid live settled maintenance: code=%d control=%+v err=%v", result.code, control, result.err)
	}
	rootstatus.RequireUnchanged(t, fixture.root, before)
}
