package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/historicalcommand"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/taskimage"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/maintenancestall"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradehistory"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/upgradereply"
	upgradestatus "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/status"

	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/probefixture"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	generationfixture "github.com/hishamkaram/delegation-layer/internal/app/migrationtarget/testsupport"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	maintenancetransport "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/transport"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorstatus"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentfixture"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/componentrouting"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/generationrecord"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/groupmigration"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativepair"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/responseclock"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/rootstatus"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/testfile"
	"github.com/hishamkaram/delegation-layer/internal/app/upgradejournal"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	inspectiongroup "github.com/hishamkaram/delegation-layer/internal/inspection/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/upgradestate"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/installation"
	installedbinding "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/binding"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	supervisorfixturegeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/generation"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	supervisorfixturestore "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/store"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/entryrefusal"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestSupervisorUpgradeDefaultBootstrapRejectsOrphansAndHistoryBeforeEffects(t *testing.T) {
	for _, name := range []string{"orphan daemon", "corrupt history"} {
		t.Run(name, func(t *testing.T) {
			store := inspectionfixture.NewInspectionStore(t)
			upgradehistory.WriteBroken(t, store.Root, name)
			probe := filepath.Join(store.Root, ".probe")
			if err := os.Remove(probe); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(probe, []byte("filesystem probe forbidden"), 0o600); err != nil {
				t.Fatal(err)
			}
			before := supervisorfixturestore.SnapshotStore(t, store.Root)
			result := supervisorEnsureOwner(Arguments{Values: commandinput.Values{Root: store.Root}}, Dependencies{})
			if result.code != 1 || result.response.SupervisorControl.Upgrade != nil {
				t.Fatalf("broken root treated as fresh: %+v", result)
			}
			if !maps.Equal(before, supervisorfixturestore.SnapshotStore(t, store.Root)) {
				t.Fatal("orphan refusal probed, rotated or changed state")
			}
		})
	}
}

func TestSupervisorUpgradeDefaultBootstrapPreservesInitialIntent(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	if eligible, err := upgradejournal.BootstrapAbsent(store.Root); err != nil || !eligible {
		t.Fatalf("fresh root lost bootstrap: %t %v", eligible, err)
	}
	base := filepath.Join(store.Root, ".supervisor")
	if err := os.MkdirAll(base, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "bootstrap.pending"), []byte(`{"schema_version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if eligible, err := upgradejournal.BootstrapAbsent(store.Root); err != nil || !eligible {
		t.Fatalf("initial intent lost recovery: %t %v", eligible, err)
	}
}

func TestSupervisorUpgradeRefusesMissingRootWithoutCreatingIt(t *testing.T) {
	for _, arguments := range []Arguments{{Values: commandinput.Values{SupervisorOptions: commandinput.SupervisorOptions{SupervisorPrepareUpgrade: true}}}, {Values: commandinput.Values{SupervisorOptions: commandinput.SupervisorOptions{SupervisorCompleteUpgrade: "upgrade-v1:" + strings.Repeat("a", 32)}}}, {Values: commandinput.Values{SupervisorOptions: commandinput.SupervisorOptions{SupervisorRefreshOwner: true}}}} {
		arguments.Root = filepath.Join(t.TempDir(), "absent")
		result := supervisorEnsureOwner(arguments, Dependencies{})
		if result.code != 1 || result.err == nil {
			t.Fatalf("missing existing root accepted: %+v", result)
		}
		if _, err := os.Lstat(arguments.Root); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("refused command created state: %v", err)
		}
	}
}

func TestSupervisorEnsureOwnerDrainingDiagnosticPreservesFailureGuidance(t *testing.T) {
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	for _, scenario := range []struct {
		name      string
		condition infraupgrade.UpgradeCondition
		cause     error
		code      int
		action    string
	}{
		{"pending", infraupgrade.UpgradePending, nil, 3, "wait_for_legacy_work"},
		{"busy", infraupgrade.UpgradeBusy, nil, 3, "wait_for_legacy_work"},
		{"fault", infraupgrade.UpgradeFault, nil, 1, "stop_and_report"},
		{"refused", infraupgrade.UpgradeRefused, nil, 1, "stop_and_report"},
		{"timeout", infraupgrade.UpgradeTimeout, nil, 1, "stop_and_report"},
		{"pending with cleanup fault", infraupgrade.UpgradePending, errors.Join(upgradestate.ErrPrivateUpgradePending, os.ErrPermission), 1, "stop_and_report"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			routing := &upgradereply.Routing{
				Route: componentrouting.New(t, fixture.component, fixture.clientB, fixture.options, openNativeSupervisorStore),
				Outcome: infraupgrade.UpgradeOutcome{Condition: scenario.condition, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}, Report: infraupgrade.UpgradeReport{
					OperationID: infraupgrade.UpgradeOperationID("upgrade-v1:" + strings.Repeat("a", 32)), Mode: infraupgrade.UpgradeReactive, Phase: infraupgrade.UpgradeDraining, Predecessor: fixture.predecessor,
				}},
				Cause: scenario.cause,
			}
			deps := fixture.dependencies()
			deps.ownerRouting = routing
			result := supervisorEnsureOwner(Arguments{Values: commandinput.Values{Root: fixture.root}}, deps)
			control := result.response.SupervisorControl
			if routing.Calls() != 1 || result.code != scenario.code || control.NextAction != scenario.action {
				t.Fatalf("draining diagnostic changed original recovery action: calls=%d code=%d control=%+v err=%v cause=%v", routing.Calls(), result.code, control, result.err, errors.Unwrap(result.err))
			}
			if control.DiagnosticSnapshotAt == "" || control.ActiveWork != "present" || control.MigrationReadiness != "blocked" || control.FirstBlocker == nil || control.FirstBlocker.NextAction != "wait_for_legacy_work" {
				t.Fatalf("original failure suppressed the later running-task diagnostic: %+v", control)
			}
			if scenario.cause != nil && (!errors.Is(result.err, os.ErrPermission) || !errors.Is(result.err, upgradestate.ErrPrivateUpgradePending)) {
				t.Fatalf("diagnostic lost original cleanup fault: %v", result.err)
			}
		})
	}
}

func TestSupervisorEnsureOwnerDrainingDiagnosticFailureRetainsBothCauses(t *testing.T) {
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	status := testfile.Read(t, fixture.statusPath)
	t.Cleanup(func() {
		if err := os.WriteFile(fixture.statusPath, status, 0o600); err != nil {
			t.Error(err)
		}
	})
	if err := os.WriteFile(fixture.statusPath, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, cause := range []error{nil, os.ErrPermission} {
		routing := &upgradereply.Routing{
			Route: componentrouting.New(t, fixture.component, fixture.clientB, fixture.options, openNativeSupervisorStore),
			Outcome: infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradePending, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}, Report: infraupgrade.UpgradeReport{
				OperationID: infraupgrade.UpgradeOperationID("upgrade-v1:" + strings.Repeat("a", 32)), Mode: infraupgrade.UpgradeReactive, Phase: infraupgrade.UpgradeDraining, Predecessor: fixture.predecessor,
			}},
			Cause: cause,
		}
		deps := fixture.dependencies()
		deps.ownerRouting = routing
		result := supervisorEnsureOwner(Arguments{Values: commandinput.Values{Root: fixture.root}}, deps)
		if routing.Calls() != 1 || result.code != 1 || result.response.SupervisorControl.NextAction != "stop_and_report" {
			t.Fatalf("failed diagnostic changed fail-stop guidance: %+v err=%v", result.response.SupervisorControl, result.err)
		}
		if !errors.Is(result.err, queueprotocol.ErrUnknown) || cause != nil && !errors.Is(result.err, cause) {
			t.Fatalf("diagnostic lost original or later observation fault: %v", result.err)
		}
	}
}

// The owner names an entry that it refused. A later diagnostic that fails for
// another reason did not see the entry corrected, so the reply keeps it. One that
// completes found no such entry, and reports what blocks now.
func TestEnsureOwnerKeepsARefusedEntryBesideAFailedDiagnostic(t *testing.T) {
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	status := testfile.Read(t, fixture.statusPath)
	refused := entryrefusal.Entry{RootID: fixture.store.RootID, Folder: "workspaces", Kind: "workspace resource", Name: "odd"}.Unexpected(nil)
	entryBlocker := func(entry string) supervisormaintenance.MaintenanceBlocker {
		return supervisormaintenance.MaintenanceBlocker{Kind: "root", Entry: entry, ReasonCode: "state_entry_unexpected", NextAction: "check_root"}
	}
	for _, scenario := range []struct {
		name    string
		found   string
		queue   []byte
		named   string
		blocker supervisormaintenance.MaintenanceBlocker
		later   error
	}{
		{"failed", "", []byte("{"), "workspaces/odd", entryBlocker("workspaces/odd"), queueprotocol.ErrUnknown},
		{"completed", "", status, "workspaces/odd", supervisormaintenance.MaintenanceBlocker{Kind: "queue", TaskID: fixture.req.TaskID, QueueState: queueprotocol.StateRunning, ReasonCode: "queue_work_present", NextAction: "wait_for_legacy_work"}, nil},
		// The blocker and the text must name the same entry.
		{"another entry", "workspaces/other", status, "workspaces/other", entryBlocker("workspaces/other"), nil},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			testfile.Write(t, fixture.statusPath, scenario.queue)
			if err := os.MkdirAll(filepath.Join(fixture.root, scenario.found), 0o700); err != nil {
				t.Fatal(err)
			}
			deps := fixture.dependencies()
			deps.ownerRouting = &upgradereply.Routing{
				Route: componentrouting.New(t, fixture.component, fixture.clientB, fixture.options, openNativeSupervisorStore),
				Outcome: infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeFault, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}, FailureFact: infraupgrade.FailureFact(refused), Report: infraupgrade.UpgradeReport{
					OperationID: infraupgrade.UpgradeOperationID("upgrade-v1:" + strings.Repeat("a", 32)), Mode: infraupgrade.UpgradeReactive, Phase: infraupgrade.UpgradeDraining, Predecessor: fixture.predecessor,
				}},
			}
			result := supervisorEnsureOwner(Arguments{Values: commandinput.Values{Root: fixture.root}}, deps)
			control := result.response.SupervisorControl
			if result.code != 1 || control.NextAction != "stop_and_report" || control.FirstBlocker == nil || *control.FirstBlocker != scenario.blocker {
				t.Fatalf("code=%d control=%+v blocker=%+v", result.code, control, control.FirstBlocker)
			}
			if message := result.err.Error(); !strings.Contains(message, scenario.named) || !strings.Contains(message, "move it out of the state root") {
				t.Fatalf("error lost the entry or its advice: %q", message)
			}
			if scenario.later != nil && !errors.Is(result.err, scenario.later) {
				t.Fatalf("error lost the later fault: %v", result.err)
			}
		})
	}
}

func TestSupervisorStatusObservesDrainStartingDuringAdmissionCheck(t *testing.T) {
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	deps := fixture.dependencies()
	deps.InitialSupervisorExecutable = fixture.clientA
	started := false
	lookup := func() installation.ExecutableLookup {
		// The initial journal read has already returned. Start draining
		// before the general admission probe takes its generation lease.
		if !started {
			supervisorfixturegeneration.WriteUpgradeDrain(t, fixture.store, fixture.predecessor)
			started = true
		}
		return deps.supervisorLookup()
	}
	status, code, err := supervisorstatus.Observe(t.Context(), fixture.store, fixture.root, lookup, supervisorControlOptions(deps), supervisorview.New("status"))
	control := status.SupervisorControl
	if !started || code != 0 || err != nil || control.Upgrade == nil || control.Upgrade.Phase != "draining" ||
		control.Upgrade.OperationID != "upgrade-v1:"+strings.Repeat("9", 32) || control.State != "blocked" || status.Error != "" {
		t.Fatalf("drain during admission probe: code=%d result=%+v error=%v pending=%t", code, control, err, errors.Is(err, upgradestate.ErrPrivateUpgradePending))
	}
}

func TestSupervisorUpgradeStatusDiagnosticFailureStopsFurtherMaintenance(t *testing.T) {
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	supervisorfixturegeneration.WriteUpgradeDrain(t, fixture.store, fixture.predecessor)
	healthy := supervisorStatus(fixture.root, fixture.dependencies(), supervisorview.New("status"))
	control := healthy.response.SupervisorControl
	if healthy.code != 0 || healthy.err != nil || control.ActiveWork != "present" || control.NextAction != "wait_for_legacy_work" {
		t.Fatalf("healthy draining status lost its observation semantics: %+v err=%v", control, healthy.err)
	}
	status := testfile.Read(t, fixture.statusPath)
	t.Cleanup(func() {
		if err := os.WriteFile(fixture.statusPath, status, 0o600); err != nil {
			t.Error(err)
		}
	})
	if err := os.WriteFile(fixture.statusPath, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	failed := supervisorStatus(fixture.root, fixture.dependencies(), supervisorview.New("status"))
	control = failed.response.SupervisorControl
	if failed.code != 1 || !errors.Is(failed.err, queueprotocol.ErrBinding) || control.NextAction != "stop_and_report" || control.DiagnosticSnapshotAt == "" {
		t.Fatalf("failed draining status invited more maintenance or lost its diagnostic: code=%d control=%+v err=%v", failed.code, control, failed.err)
	}
}

func drainingStatusUnderInterruption(t *testing.T, interrupt func(context.Context) (context.Context, <-chan struct{}, context.CancelFunc)) commandResult {
	t.Helper()
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	supervisorfixturegeneration.WriteUpgradeDrain(t, fixture.store, fixture.predecessor)
	deps := fixture.dependencies()
	store, err := taskdir.OpenExistingStoreMetadataContext(t.Context(), fixture.root, deps.storeDependencies().registry())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := store.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	observed, found, err := upgradejournal.Active(t.Context(), store)
	if err != nil || !found || observed.Phase != upgradestate.UpgradeDraining {
		t.Fatalf("draining fixture = %+v found=%t err=%v", observed, found, err)
	}
	// The clock advances only once the scan is stalled on its lease, so the
	// interruption never lands on an earlier step.
	return responseclock.Run(t, func() commandResult {
		ctx, ended, cancel := interrupt(t.Context())
		defer cancel()
		store.SetFaultInjector(&maintenancestall.Lease{Release: ended})
		return commandOutcome(upgradestatus.Status(ctx, store, deps.supervisorLookup, supervisorControlOptions(deps), supervisorview.New("status"), observed))
	})
}

// A draining status whose own maintenance scan runs out of time blames no
// task and hands the retained operation to its owner; the failed retained
// diagnostic keeps that deadline guidance. Cancellation stops.
func TestDrainingStatusMaintenanceInterruptionGuidance(t *testing.T) {
	for _, fixture := range []struct {
		name      string
		interrupt func(context.Context) (context.Context, <-chan struct{}, context.CancelFunc)
		reason    string
		next      string
	}{
		{"deadline", func(parent context.Context) (context.Context, <-chan struct{}, context.CancelFunc) {
			// The scan's own deadline comes before this one.
			ctx, cancel := context.WithTimeout(parent, 300*time.Millisecond)
			return ctx, ctx.Done(), cancel
		}, supervisormaintenance.MaintenanceDeadlineReason, "run_supervisor_ensure_owner"},
		{"cancellation", func(parent context.Context) (context.Context, <-chan struct{}, context.CancelFunc) {
			ctx, cancel := context.WithCancel(parent)
			ended := make(chan struct{})
			// ctx.Done closes before the scan's derived context is canceled;
			// cancel returns only after it is.
			time.AfterFunc(300*time.Millisecond, func() {
				cancel()
				close(ended)
			})
			return ctx, ended, cancel
		}, supervisormaintenance.MaintenanceCanceledReason, "stop_and_report"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			result := drainingStatusUnderInterruption(t, fixture.interrupt)
			control := result.response.SupervisorControl
			if result.code != 1 || result.err == nil || control.ReasonCode != fixture.reason || control.NextAction != fixture.next {
				t.Fatalf("code=%d reason=%q next=%q err=%v", result.code, control.ReasonCode, control.NextAction, result.err)
			}
			if control.FirstBlocker == nil || control.FirstBlocker.Kind != "observation" || control.FirstBlocker.TaskID != "" || control.FirstBlocker.ReasonCode != fixture.reason {
				t.Fatalf("interruption blamed a resource: %+v", control.FirstBlocker)
			}
			if control.Upgrade == nil || control.Upgrade.Diagnostic == nil {
				t.Fatal("retained upgrade diagnostic was not attempted")
			}
		})
	}
}

// A verified maintenance-deadline timeout skips the second full diagnostic
// scan and asks for the same request again; any other timeout keeps both the
// diagnostic and stop_and_report.
func TestEnsureOwnerMaintenanceDeadlineSkipsRepeatedDiagnostic(t *testing.T) {
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	for _, scenario := range []struct {
		reason     string
		next       string
		diagnostic bool
	}{
		{supervisormaintenance.MaintenanceDeadlineReason, "repeat_supervisor_ensure_owner", false},
		{"", "stop_and_report", true},
	} {
		routing := &upgradereply.Routing{
			Route: componentrouting.New(t, fixture.component, fixture.clientB, fixture.options, openNativeSupervisorStore),
			Outcome: infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeTimeout, ReasonCode: scenario.reason, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}, Report: infraupgrade.UpgradeReport{
				OperationID: infraupgrade.UpgradeOperationID("upgrade-v1:" + strings.Repeat("a", 32)), Mode: infraupgrade.UpgradeReactive, Phase: infraupgrade.UpgradeDraining, Predecessor: fixture.predecessor,
			}},
		}
		deps := fixture.dependencies()
		deps.ownerRouting = routing
		result := supervisorEnsureOwner(Arguments{Values: commandinput.Values{Root: fixture.root}}, deps)
		control := result.response.SupervisorControl
		if routing.Calls() != 1 || result.code != 1 || control.NextAction != scenario.next || (control.DiagnosticSnapshotAt != "") != scenario.diagnostic {
			t.Fatalf("reason %q: calls=%d code=%d control=%+v", scenario.reason, routing.Calls(), result.code, control)
		}
	}
}

func TestSupervisorUpgradeStatusUnavailablePredecessorPreservesDrain(t *testing.T) {
	for _, endpoint := range []string{"absent", "refused"} {
		t.Run(endpoint, func(t *testing.T) {
			fixture := newUnavailableUpgradeDiagnosticFixture(t, endpoint)
			var stdout, stderr bytes.Buffer
			code := Run([]string{"--root", fixture.root, "supervisor", "status", "--json"}, &stdout, &stderr, fixture.dependencies())
			response := historicalcommand.Decode(t, stdout.Bytes(), stderr.Bytes(), code)
			if code != 0 || response.Error != "" {
				t.Fatalf("clean unavailable predecessor is not a status fault: code=%d stdout=%s stderr=%s", code, &stdout, &stderr)
			}
			assertUnavailableUpgradeDiagnostic(t, response.SupervisorControl)
		})
	}
}

func TestSupervisorEnsureOwnerUnavailablePredecessorPreservesDrain(t *testing.T) {
	cleanupFault := errors.Join(upgradestate.ErrPrivateUpgradePending, os.ErrPermission)
	for _, scenario := range []struct {
		name     string
		endpoint string
		cause    error
		code     int
	}{
		{name: "absent", endpoint: "absent", code: 3},
		{name: "absent/cleanup-fault", endpoint: "absent", cause: cleanupFault, code: 1},
		{name: "refused", endpoint: "refused", code: 3},
		{name: "refused/cleanup-fault", endpoint: "refused", cause: cleanupFault, code: 1},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			fixture := newUnavailableUpgradeDiagnosticFixture(t, scenario.endpoint)
			routing := &upgradereply.Routing{
				Route: componentrouting.New(t, fixture.component, fixture.clientB, fixture.options, openNativeSupervisorStore),
				Outcome: infraupgrade.UpgradeOutcome{
					Condition: infraupgrade.UpgradePending,
					Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed},
					Report: infraupgrade.UpgradeReport{
						OperationID: infraupgrade.UpgradeOperationID("upgrade-v1:" + strings.Repeat("9", 32)),
						Mode:        infraupgrade.UpgradeOperationRequired,
						Phase:       infraupgrade.UpgradeDraining,
						Predecessor: fixture.predecessor,
					},
				},
				Cause: scenario.cause,
			}
			deps := fixture.dependencies()
			deps.ownerRouting = routing
			result := supervisorCommand(Arguments{Values: commandinput.Values{Root: fixture.root, SupervisorOptions: commandinput.SupervisorOptions{SupervisorAction: "ensure-owner"}}}, deps)
			if routing.Calls() != 1 || result.code != scenario.code {
				t.Fatalf("ensure-owner route/result changed: calls=%d code=%d want=%d err=%v", routing.Calls(), result.code, scenario.code, result.err)
			}
			control := result.response.SupervisorControl
			assertUnavailableUpgradeDiagnostic(t, control)
			if scenario.cause == nil {
				if result.err != nil {
					t.Fatalf("unavailable diagnostic changed the pending drain: code=%d control=%+v err=%v", result.code, control, result.err)
				}
				return
			}
			if !errors.Is(result.err, os.ErrPermission) || !errors.Is(result.err, upgradestate.ErrPrivateUpgradePending) {
				t.Fatalf("unavailable diagnostic hid the concrete cleanup fault: code=%d control=%+v err=%v", result.code, control, result.err)
			}
		})
	}
}

func assertUnavailableUpgradeDiagnostic(t *testing.T, control *controlresponse.SupervisorControl) {
	t.Helper()
	if control == nil || control.Upgrade == nil {
		t.Fatalf("unavailable diagnostic lost the upgrade report: %+v", control)
	}
	if control.Upgrade.OperationID != "upgrade-v1:"+strings.Repeat("9", 32) || control.Upgrade.Mode != "operation_required" || control.Upgrade.Phase != "draining" || control.MigrationPhase != "draining" || control.Upgrade.Completed {
		t.Fatalf("unavailable diagnostic changed upgrade identity or progress: %+v", control)
	}
	if control.ActiveWork != "unknown" || control.MigrationReadiness != "unknown" || control.DiagnosticSnapshotAt == "" {
		t.Fatalf("unavailable queue was presented as observed work or clear maintenance: %+v", control)
	}
	blocker := supervisormaintenance.MaintenanceBlocker{Kind: "observation", ReasonCode: "predecessor_unavailable", NextAction: "stop_and_report"}
	if control.NextAction != "stop_and_report" || control.FirstBlocker == nil || *control.FirstBlocker != blocker {
		t.Fatalf("unavailable predecessor lost its observation blocker: control=%+v blocker=%+v", control, control.FirstBlocker)
	}
}

func newUnavailableUpgradeDiagnosticFixture(t *testing.T, endpoint string) *historicalSupervisorFixture {
	t.Helper()
	fixture := prepareHistoricalObservationPhase(t, queueprotocol.StateRunning)
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	waits := fixture.component.DaemonWaits()
	if err := fixture.component.StopDaemons(ctx, waits); err != nil {
		t.Fatal(err)
	}
	if err := componentfixture.Await(ctx, waits); err != nil {
		t.Fatal(err)
	}
	socketPath := strings.TrimPrefix(fixture.predecessor.Endpoint, "unix:")
	if _, err := os.Lstat(socketPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stopped historical fixture left an unexpected endpoint: %v", err)
	}
	if endpoint == "refused" {
		refused := leaveRefusedUpgradeDiagnosticEndpoint(t, socketPath)
		t.Cleanup(func() { refused.assertSocketPreserved(t) })
	} else {
		t.Cleanup(func() {
			if _, err := os.Lstat(socketPath); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("diagnostic recreated the absent endpoint: %v", err)
			}
		})
	}
	supervisorfixturegeneration.WriteUpgradeDrain(t, fixture.store, fixture.predecessor)
	journalPath := filepath.Join(fixture.root, ".supervisor", "bootstrap.pending")
	journal := testfile.Read(t, journalPath)
	before := snapshotObservationPhaseRecords(t, fixture)
	taskBefore := taskimage.Capture(t, fixture.root, fixture.req.TaskID)
	commands := observePhaseStatusCommands(fixture)
	t.Cleanup(func() {
		testfile.Require(t, journalPath, journal)
		assertObservationPhaseRecords(t, before)
		if after := taskimage.Capture(t, fixture.root, fixture.req.TaskID); !taskimage.Equal(taskBefore, after) {
			t.Error("diagnostic changed or closed the admitted task")
		}
		assertObservationPhaseNoMutation(t, commands())
	})
	return fixture
}

func leaveRefusedUpgradeDiagnosticEndpoint(t *testing.T, path string) refusedEndpointAppFixture {
	t.Helper()
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	listener.SetUnlinkOnClose(false)
	if err = listener.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	dialer := net.Dialer{Timeout: 10 * time.Second}
	connection, dialErr := dialer.DialContext(t.Context(), "unix", path)
	if connection != nil {
		if closeErr := connection.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}
	if !errors.Is(dialErr, syscall.ECONNREFUSED) {
		t.Fatalf("closed predecessor endpoint is not a proven refusal: %v", dialErr)
	}
	return refusedEndpointAppFixture{socketPath: path, socket: info}
}

func TestSupervisorUpgradeDiagnosticUsesInstalledPairAfterOldRemoval(t *testing.T) {
	store, deps, original, owner := newOwnedSupervisorProbeTestFixture(t)
	old := original.Binding()
	currentClient, currentDaemon := writePublicContinuationPair(t, owner.Base(), "D")
	pin, err := store.PinRootContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	data, err := controlrecord.MarshalCanonical(map[string]any{"schema_version": task.SchemaVersion, "drain_v1": map[string]any{"root": map[string]any{"path": pin.Root(), "id": pin.RootID(), "device": pin.Device(), "inode": pin.Inode()}, "predecessor": old, "operation_id": "upgrade-v1:" + strings.Repeat("9", 32), "mode": "reactive", "phase": "draining"}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(store.Root, ".supervisor", "bootstrap.pending"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{old.ClientExecutable, old.DaemonExecutable} {
		if err = os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	client, err := maintenancetransport.OpenClient(ctx, store, old, currentClient, currentDaemon, deps.SupervisorOptions)
	defer func() { probefixture.SettleSupervisorProbeTestClient(t, client, err) }()
	if err != nil || client == nil {
		t.Fatalf("deleted predecessor pair blocked installed diagnostic transport: %v", err)
	}
	if client.Binding() != old || client.RuntimeBinding().ClientExecutable != currentClient || client.RuntimeBinding().DaemonExecutable != currentDaemon {
		t.Fatalf("diagnostic changed logical provenance or selected a mixed pair: logical=%+v runtime=%+v", client.Binding(), client.RuntimeBinding())
	}
	if _, err = client.Snapshot(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(old.ClientExecutable); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("diagnostic recreated predecessor client")
	}
	if _, err = os.Stat(old.DaemonExecutable); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("diagnostic recreated predecessor daemon")
	}
}

func TestSupervisorUpgradeStatusReportsBoundDiagnosticWithoutMutation(t *testing.T) {
	fixture := newUnavailableUpgradeDiagnosticFixture(t, "absent")
	var stdout, stderr bytes.Buffer
	code := Run([]string{"--root", fixture.root, "supervisor", "status", "--json"}, &stdout, &stderr, fixture.dependencies())
	response := historicalcommand.Decode(t, stdout.Bytes(), stderr.Bytes(), code)
	assertUnavailableUpgradeDiagnostic(t, response.SupervisorControl)
	upgrade := response.SupervisorControl.Upgrade
	if code != 0 || response.RootID != fixture.store.RootID || upgrade.Diagnostic == nil {
		t.Fatalf("status lost the bounded upgrade diagnostic: code=%d stdout=%s stderr=%s", code, &stdout, &stderr)
	}
	diagnostic := upgrade.Diagnostic
	if diagnostic.Migration != "absent" || diagnostic.Target != "absent" || diagnostic.SelectedPair != "unselected" || diagnostic.PredecessorStart != "none" || diagnostic.ObservedAt == "" {
		t.Fatalf("unexpected retained upgrade facts: %+v", diagnostic)
	}
	if strings.Contains(stdout.String(), fixture.root) || strings.Contains(stdout.String(), fixture.predecessor.ClientExecutable) {
		t.Fatal("public upgrade diagnostic exposed private paths")
	}
}

func TestSupervisorUpgradePrecontactFailureIsLocal(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got := supervisorEnsureOwnerContext(ctx, Arguments{}, Dependencies{}, "")
	entries := got.response.SupervisorControl.ClientFailures
	if got.code != 1 || len(entries) != 1 || entries[0].Phase != "prepare" || entries[0].Step != "records" || entries[0].OutcomeUnknown {
		t.Fatalf("precontact failure not identified: %+v", entries)
	}
}

func TestSupervisorUpgradeMissingExactCompletionHasLocalDiagnostic(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	before := rootstatus.Snapshot(t, store.Root)
	operation := "upgrade-v1:" + strings.Repeat("d", 32)
	got := supervisorEnsureOpened(t.Context(), Arguments{Values: commandinput.Values{SupervisorOptions: commandinput.SupervisorOptions{SupervisorCompleteUpgrade: operation}}}, Dependencies{}, store)
	entries := got.response.SupervisorControl.ClientFailures
	if got.code != 1 || !errors.Is(got.err, upgradestate.ErrPrivateUpgradeNotRetained) || got.response.SupervisorControl.NextAction != "stop_and_report" || got.response.SupervisorControl.Upgrade != nil {
		t.Fatalf("missing exact OP fabricated completion or lost Stop: %+v err=%v", got.response.SupervisorControl, got.err)
	}
	if len(entries) != 1 || entries[0].Phase != "prepare" || entries[0].Step != "records" || entries[0].Cause != "operational" || entries[0].OutcomeUnknown {
		t.Fatalf("missing exact OP lost local diagnostic: %+v", entries)
	}
	encoded, err := json.Marshal(got.response)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), store.Root) || strings.Contains(string(encoded), operation) {
		t.Fatalf("missing exact OP exposed private or unverified subject: %s", encoded)
	}
	rootstatus.RequireUnchanged(t, store.Root, before)
}

func TestSupervisorCompletedUpgradeReplayPreservesStaleInspection(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	target := generationfixture.Binding(store.Root, "completed", true)
	target.ExecutableIdentity, target.ClientSHA256, target.DaemonSHA256 = execidentity.ExecutableIdentityInstalledPathV1, "", ""
	legacy := target
	legacy.ConfigDigest = taskdigest.ComputeSHA256([]byte("prior inspection configuration"))
	generationrecord.WritePrivate(t, store, target)
	generationrecord.WriteGroup(t, store, legacy)
	operation := upgradehistory.WriteCompletedInspection(t, store, legacy, target)
	before := rootstatus.Snapshot(t, store.Root)
	outcome, done, err := upgradejournal.Completion(t.Context(), store, operation)
	if err != nil || !done || !outcome.Report.Completed || outcome.Report.OperationID != operation {
		t.Fatalf("historical Complete ceased to be read-only: done=%t outcome=%+v err=%v", done, outcome, err)
	}
	rootstatus.RequireUnchanged(t, store.Root, before)
	groupmigration.Publish(t, store, supervisorgeneration.InspectionGroup(store.RootID, legacy), supervisorgeneration.InspectionGroup(store.RootID, target))
	before = rootstatus.Snapshot(t, store.Root)
	outcome, done, err = upgradejournal.Completion(t.Context(), store, operation)
	if err != nil || !done || !outcome.Report.Completed {
		t.Fatalf("current edge lost read-only historical replay: done=%t outcome=%+v err=%v", done, outcome, err)
	}
	rootstatus.RequireUnchanged(t, store.Root, before)
}

func TestSupervisorUninitializedPublicReadinessUsesInstalledPairMetadata(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	client, _ := nativepair.Require(t)
	deps := Dependencies{InitialSupervisorExecutable: client}
	before := rootstatus.Snapshot(t, store.Root)
	result := supervisorStatus(store.Root, deps, supervisorview.New("status"))
	control := result.response.SupervisorControl
	if result.code != 0 || result.err != nil || control.State != "not_initialized" || control.NextAction != "none" || control.InstallationBinding == nil {
		t.Fatalf("uninitialized status changed: code=%d control=%+v err=%v", result.code, control, result.err)
	}
	binding := control.InstallationBinding
	if binding.Relation != installedbinding.BindingNotInitialized || binding.Client.SelectedAvailability != installedbinding.AvailabilityPresent || binding.Daemon.SelectedAvailability != installedbinding.AvailabilityPresent {
		t.Fatalf("uninitialized public pair metadata is not ready for bootstrap-on-dispatch: %+v", binding)
	}
	data, err := json.Marshal(result.response)
	if err != nil || !json.Valid(data) {
		t.Fatalf("invalid public status: %v", err)
	}
	if pending, err := inspectiongroup.GroupMigrationPending(t.Context(), store); err != nil || pending {
		t.Fatalf("passive status created an inspection edge: %v", err)
	}
	rootstatus.RequireUnchanged(t, store.Root, before)
	if _, found, err := bindingrecord.Read(store.Root); err != nil || found {
		t.Fatalf("passive status bootstrapped Native: found=%t err=%v", found, err)
	}
}
