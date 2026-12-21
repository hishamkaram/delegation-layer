package supervisormigration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app/migrationqueue"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	maintenanceguidance "github.com/hishamkaram/delegation-layer/internal/app/supervisormaintenance/guidance"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/supervisorroot"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	maintenancecore "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/budgetfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisormigration"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func maintenancePublicFailureFixture(activity string) *maintenancecore.MaintenanceError {
	blocker := &maintenancecore.MaintenanceBlocker{Kind: "task", TaskID: "cccccccccccccccccccccccccccccccc", ReasonCode: "lifetime_closure_unproven", NextAction: "human_review_task"}
	busy := grouprecord.ErrGroupMigrationBusy
	if activity == "present" {
		blocker = &maintenancecore.MaintenanceBlocker{Kind: "queue", QueueState: queueprotocol.StateRunning, ReasonCode: "queue_work_present", NextAction: "wait_for_legacy_work"}
		busy = pueue.ErrPrivateSupervisorMigrationBusy
	}
	return &maintenancecore.MaintenanceError{Assessment: maintenancecore.MaintenanceAssessment{Readiness: "blocked", ActiveWork: activity, FirstBlocker: blocker}, Cause: busy}
}

func TestSupervisorMaintenancePublicFailureDoesNotInventQueueWait(t *testing.T) {
	cleanup := &taskdir.LifetimeOwnerCleanupError{}
	if !taskdir.CleanupFault(cleanup) {
		t.Fatal("fixture lost the typed storage cleanup fault")
	}
	for _, fixture := range []struct {
		name, activity string
		fault          error
		faultInside    bool
	}{
		{"closure_only", "none", nil, false},
		{"identity_fault", "none", taskfault.ErrIdentityMismatch, false},
		{"storage_fault_with_queue_activity", "present", os.ErrPermission, false},
		{"storage_fault_inside_assessment", "none", os.ErrPermission, true},
		{"cleanup_fault", "none", cleanup, false},
		{"canceled", "none", context.Canceled, false},
		{"deadline", "none", context.DeadlineExceeded, false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			diagnostic := maintenancePublicFailureFixture(fixture.activity)
			busy := diagnostic.Cause
			cause := maintenancePublicFailureCause(diagnostic, fixture.fault, fixture.faultInside)
			result, exitCode, resultErr := supervisormigration.Failure(supervisorview.New("migrate"), cause)
			control := result.SupervisorControl
			if exitCode != 1 || resultErr == nil {
				t.Fatalf("maintenance refusal did not remain a failure: %+v", result)
			}
			if control.ReasonCode == "active_work" || strings.Contains(resultErr.Error(), "Wait for queued or running work") {
				t.Errorf("maintenance assessment became false queue guidance: control=%+v error=%q", control, resultErr.Error())
			}
			if control.ActiveWork != fixture.activity {
				t.Errorf("public reason changed independently observed queue activity: %+v", control)
			}
			wantAction := "human_review_task"
			if fixture.fault != nil {
				wantAction = "stop_and_report"
			}
			if control.NextAction != wantAction {
				t.Errorf("maintenance action=%q want=%q", control.NextAction, wantAction)
			}
			assertMaintenancePublicCauses(t, resultErr, diagnostic, busy, fixture.fault)
		})
	}
}

func maintenancePublicFailureCause(diagnostic *maintenancecore.MaintenanceError, fault error, inside bool) error {
	if inside {
		diagnostic.Cause = errors.Join(diagnostic.Cause, fault)
		return diagnostic
	}
	if fault != nil {
		return errors.Join(diagnostic, fault)
	}
	return diagnostic
}

func TestSupervisorMaintenancePublicQueueWaitKeepsLegacyCompatibility(t *testing.T) {
	activity := maintenancecore.QueueActivity([]queuestatus.Job{{ID: 7, State: queueprotocol.StateRunning}})
	if activity != "present" || infrapreparation.PreparationReasonActiveWork.Validate() != nil {
		t.Fatal("fixture requires positive queue activity and the existing active_work recovery reason")
	}
	for _, legacy := range []bool{false, true} {
		diagnostic := maintenancePublicFailureFixture(activity)
		var cause error = diagnostic
		if legacy {
			cause = &recoveryfault.PrivateRecoveryError{ReasonCode: string(infrapreparation.PreparationReasonActiveWork), Err: diagnostic}
		}
		result, exitCode, resultErr := supervisormigration.Failure(supervisorview.New("migrate"), cause)
		control := result.SupervisorControl
		if exitCode != 1 || resultErr == nil || control.ActiveWork != "present" || control.ReasonCode != "active_work" || control.NextAction != "wait_for_legacy_work" || !strings.Contains(resultErr.Error(), "Wait for queued or running work before migrating.") {
			t.Fatalf("positive queue activity lost its existing guidance: legacy=%t control=%+v error=%v", legacy, control, resultErr)
		}
		assertMaintenancePublicCauses(t, resultErr, diagnostic, diagnostic.Cause, nil)
	}
}

func TestSupervisorMaintenancePublicLegacyQueueReasonCannotHideFault(t *testing.T) {
	if infrapreparation.PreparationReasonActiveWork.Validate() != nil {
		t.Fatal("fixture requires the existing active_work recovery reason")
	}
	diagnostic := maintenancePublicFailureFixture("present")
	recovery := &recoveryfault.PrivateRecoveryError{ReasonCode: string(infrapreparation.PreparationReasonActiveWork), Err: diagnostic}
	result, _, resultErr := supervisormigration.Failure(supervisorview.New("migrate"), errors.Join(recovery, os.ErrPermission))
	if resultErr == nil {
		t.Fatal("joined storage fault did not remain a public failure")
	}
	if result.SupervisorControl.ReasonCode == "active_work" || strings.Contains(resultErr.Error(), "Wait for queued or running work") {
		t.Error("legacy recovery reason hid the independent storage fault in public guidance")
	}
	assertMaintenancePublicCauses(t, resultErr, diagnostic, diagnostic.Cause, os.ErrPermission)
}

func TestSupervisorMaintenancePublicJSONKeepsQueueAndClosureSeparate(t *testing.T) {
	for _, fixture := range []struct {
		name, activity, reason, next, message string
		fault                                 error
	}{
		{"closure", "none", "", "human_review_task", "Supervisor maintenance is blocked.", nil},
		{"identity_fault", "none", "", "stop_and_report", "Delegate could not safely migrate the legacy supervisor.", taskfault.ErrIdentityMismatch},
		{"queue_activity", "present", "active_work", "wait_for_legacy_work", "Supervisor maintenance is blocked. Wait for queued or running work before migrating.", nil},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			diagnostic := maintenancePublicFailureFixture(fixture.activity)
			cause := errors.Join(diagnostic, fixture.fault)
			result, _, resultErr := supervisormigration.Failure(supervisorview.New("migrate"), cause)
			var output bytes.Buffer
			if err := responsejson.WriteResponse(&output, "supervisor", &result, resultErr); err != nil {
				t.Fatal(err)
			}
			var public struct {
				Error   string `json:"error"`
				Control struct {
					Activity string `json:"active_work"`
					Reason   string `json:"reason_code"`
					Next     string `json:"next_action"`
				} `json:"supervisor_control"`
			}
			if err := json.Unmarshal(output.Bytes(), &public); err != nil {
				t.Fatal(err)
			}
			if public.Error != fixture.message || public.Control.Activity != fixture.activity || public.Control.Reason != fixture.reason || public.Control.Next != fixture.next {
				t.Fatalf("wrong public maintenance projection: %s", output.Bytes())
			}
			assertMaintenancePublicCauses(t, resultErr, diagnostic, diagnostic.Cause, fixture.fault)
		})
	}
}

func TestSupervisorMaintenancePublicDetailCompletesBaseSentence(t *testing.T) {
	diagnostic := maintenancePublicFailureFixture("present")
	for _, message := range []string{"Supervisor recovery failed", "Supervisor recovery failed."} {
		public := supervisorfailure.Public(message, diagnostic)
		if public.Error() != "Supervisor recovery failed. Wait for queued or running work before migrating." {
			t.Fatalf("base and detail did not form complete sentences: %q", public.Error())
		}
		assertMaintenancePublicCauses(t, public, diagnostic, diagnostic.Cause, nil)
	}
}

func assertMaintenancePublicCauses(t *testing.T, err error, diagnostic *maintenancecore.MaintenanceError, busy, fault error) {
	t.Helper()
	if !errors.Is(err, busy) || (fault != nil && !errors.Is(err, fault)) {
		t.Fatal("public error lost a cause from the maintenance graph")
	}
	var retained *maintenancecore.MaintenanceError
	if !errors.As(err, &retained) || retained != diagnostic {
		t.Fatal("public error lost the exact typed maintenance assessment")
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
	result, code, failure := supervisormigration.Failure(supervisorview.New("migrate"), cause)
	if code != 1 || !errors.Is(failure, grouprecord.ErrGroupMigrationBusy) {
		t.Fatalf("closure-only refusal lost its cause: code=%d err=%v", code, failure)
	}
	control := result.SupervisorControl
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

func TestSupervisorMigrationJoinedFaultRetainsStopGuidance(t *testing.T) {
	blocker := &maintenancecore.MaintenanceBlocker{Kind: "task", TaskID: "cccccccccccccccccccccccccccccccc", ReasonCode: "lifetime_closure_unproven", NextAction: "human_review_task"}
	pending := &maintenancecore.MaintenanceError{Assessment: maintenancecore.MaintenanceAssessment{Readiness: "blocked", ActiveWork: "none", FirstBlocker: blocker}, Cause: grouprecord.ErrGroupMigrationBusy}
	result, _, resultErr := supervisormigration.Failure(supervisorview.New("migrate"), errors.Join(pending, os.ErrPermission))
	maintenanceguidance.ApplyGuidance(result.SupervisorControl)
	control := result.SupervisorControl
	if control.ActiveWork != "none" || control.MigrationReadiness != "unknown" || control.NextAction != "stop_and_report" || control.FirstBlocker == nil || control.FirstBlocker.NextAction != "stop_and_report" || !errors.Is(resultErr, os.ErrPermission) {
		t.Fatalf("joined fault hidden: control=%+v blocker=%+v err=%v", control, control.FirstBlocker, resultErr)
	}
}
