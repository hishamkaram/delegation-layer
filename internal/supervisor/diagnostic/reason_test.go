package diagnostic

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"

	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/guisession"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/waitcustody"
	maintenancepolicy "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestFailureReasonEmptyRecoveryReasonKeepsObservationClassification(t *testing.T) {
	// A valid empty resident reason is authoritative only for queue activity;
	// it cannot hide a client-local observation fault. Local domain builders
	// supply named reasons; bare legacy busy errors still infer queue activity.
	for _, c := range []struct {
		cause error
		want  string
	}{
		{pueue.ErrPrivateSupervisorMigrationBusy, ""},
		{context.DeadlineExceeded, "observation_failed"},
		{context.Canceled, "observation_failed"},
	} {
		wrapped := &recoveryfault.PrivateRecoveryError{ReasonCode: "", Err: c.cause}
		if got := FailureReason(wrapped); got != c.want {
			t.Fatalf("empty recovery reason: got %q want %q", got, c.want)
		}
		if !errors.Is(wrapped, c.cause) {
			t.Fatal("reason selection changed error identity")
		}
	}
	if got := FailureReason(pueue.ErrPrivateSupervisorMigrationBusy); got != "active_work" {
		t.Fatalf("bare legacy busy reason=%q want active_work", got)
	}
}

func TestFailureReasonInvalidRecoveryReasonCannotSupplyQueueAuthority(t *testing.T) {
	wrapped := &recoveryfault.PrivateRecoveryError{ReasonCode: "invalid-preparation-reason", Err: pueue.ErrPrivateSupervisorMigrationBusy}
	if got := FailureReason(wrapped); got != "active_work" || !errors.Is(wrapped, pueue.ErrPrivateSupervisorMigrationBusy) {
		t.Fatalf("invalid reason changed queue classification or cause identity: reason=%q", got)
	}
}

func TestFailureReasonRuntimeRestartDetails(t *testing.T) {
	for _, fixture := range []struct {
		reason string
		cause  error
	}{
		{"runtime_restart_pending", restartstate.ErrPrivateRuntimeRestartPending},
		{"successor_owner_pending", restartstate.ErrPrivateRuntimeRestartPending},
		{"successor_retirement_limit", errors.New("private retirement refusal")},
		{"successor_birth_unknown", errors.Join(restartstate.ErrPrivateRuntimeRestartPending, queueprotocol.ErrUnknown)},
		{"successor_not_ready", errors.Join(restartstate.ErrPrivateRuntimeRestartPending, context.DeadlineExceeded)},
		{"successor_wait_custody_unknown", waitcustody.ErrDaemonWaitCustody},
	} {
		t.Run(fixture.reason, func(t *testing.T) {
			cause := &restartstate.PrivateRuntimeRestartError{ReasonCode: fixture.reason, Err: fixture.cause}
			if got := FailureReason(cause); got != fixture.reason {
				t.Fatalf("runtime restart detail lost: got %q want %q", got, fixture.reason)
			}
			if got := FailureReason(errors.Join(cause, os.ErrPermission)); got != fixture.reason {
				t.Fatalf("joined fault erased the bounded runtime diagnostic: got %q want %q", got, fixture.reason)
			}
		})
	}
	if got := FailureReason(restartstate.ErrPrivateRuntimeRestartPending); got != "runtime_restart_pending" {
		t.Fatalf("bare runtime fence reason=%q", got)
	}
}

func TestFailureReasonRuntimeRestartRejectsUnvalidatedDetails(t *testing.T) {
	for _, reason := range []string{"/private/fixture/secret", "active_work", "state_unreadable", ""} {
		cause := &restartstate.PrivateRuntimeRestartError{ReasonCode: reason, Err: restartstate.ErrPrivateRuntimeRestartPending}
		if got := FailureReason(cause); got != "runtime_restart_pending" {
			t.Fatalf("unvalidated runtime detail escaped its owner: input=%q got=%q", reason, got)
		}
		if got := FailureReason(errors.Join(cause, context.DeadlineExceeded)); got != "observation_failed" {
			t.Fatalf("unknown runtime detail hid an observation failure: %q", got)
		}
	}
}

func TestFailureReasonResidentReasonPrecedesRuntimeDetails(t *testing.T) {
	runtime := &restartstate.PrivateRuntimeRestartError{ReasonCode: "successor_birth_unknown", Err: restartstate.ErrPrivateRuntimeRestartPending}
	resident := &recoveryfault.PrivateRecoveryError{ReasonCode: "state_unreadable", Err: queueprotocol.ErrBinding}
	if got := FailureReason(errors.Join(resident, runtime)); got != "state_unreadable" {
		t.Fatalf("runtime detail replaced validated resident classification: %q", got)
	}
	if err := infrapreparation.PreparationReason(FailureReason(runtime)).Validate(); err != nil {
		t.Fatalf("runtime reason is not representable across the preparation boundary: %v", err)
	}
}

// The relay's own deadline is its cause, so the unresolved GUI session reason
// wins over the generic observation reason a deadline would otherwise select.
func TestFailureReasonNamesUnresolvedGUISessionBirth(t *testing.T) {
	err := fmt.Errorf("%w: %w", guisession.ErrUnresolved, context.DeadlineExceeded)
	if got := FailureReason(err); got != GUISessionUnresolvedReason {
		t.Fatalf("reason %q", got)
	}
	if got := FailureReason(fmt.Errorf("%w: %w", guisession.ErrUnavailable, context.DeadlineExceeded)); got != "observation_failed" {
		t.Fatalf("unavailable relay reason %q", got)
	}
	helper := fmt.Errorf("start supervisor: %w", &guisession.EstablishmentFailedError{Reason: infrapreparation.PreparationReasonStateUnreadable})
	if got := FailureReason(helper); got != string(infrapreparation.PreparationReasonStateUnreadable) {
		t.Fatalf("helper-classified reason %q", got)
	}
	if got := FailureReason(&guisession.EstablishmentFailedError{}); got != GUISessionUnresolvedReason {
		t.Fatalf("unclassified helper reason %q", got)
	}
}

// A failed durability proof keeps its own class: no queue, recovery or
// observation reason is decided beside it, while a reason another process
// decided is still reported. Without the proof failure the same causes keep
// their reasons.
func TestFailureReasonDecidesNoReasonBesideAFailedProof(t *testing.T) {
	proof := fmt.Errorf("%w: control directory proof: injected", prooferr.ErrUncertainDurability)
	for _, c := range []struct {
		name  string
		cause error
		want  string
	}{
		{"busy", pueue.ErrPrivateSupervisorMigrationBusy, "active_work"},
		{"observation", queueprotocol.ErrUnknown, "observation_failed"},
		{"recovery", &recoveryfault.PrivateRecoveryError{ReasonCode: "state_unreadable", Err: errors.New("unreadable")}, "state_unreadable"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := FailureReason(c.cause); got != c.want {
				t.Fatalf("proven %s reason = %q, want %q", c.name, got, c.want)
			}
			if got := FailureReason(errors.Join(c.cause, proof)); got != "" {
				t.Fatalf("%s reason beside a failed proof = %q, want none", c.name, got)
			}
		})
	}
	owner := &restartstate.PrivateRuntimeRestartError{ReasonCode: "runtime_restart_pending", Err: restartstate.ErrPrivateRuntimeRestartPending}
	if got := FailureReason(errors.Join(owner, proof)); got != "runtime_restart_pending" {
		t.Fatalf("owner-reported reason beside a failed proof = %q, want runtime_restart_pending", got)
	}
}

func maintenanceFailureReasonFixture(activity string, busy error) *maintenancepolicy.MaintenanceError {
	blocker := &maintenancepolicy.MaintenanceBlocker{Kind: "task", TaskID: "cccccccccccccccccccccccccccccccc", ReasonCode: "lifetime_closure_unproven", NextAction: "human_review_task"}
	if activity == "present" {
		blocker = &maintenancepolicy.MaintenanceBlocker{Kind: "queue", QueueState: queueprotocol.StateRunning, ReasonCode: "queue_work_present", NextAction: "wait_for_legacy_work"}
	}
	return &maintenancepolicy.MaintenanceError{Assessment: maintenancepolicy.MaintenanceAssessment{Readiness: "blocked", ActiveWork: activity, FirstBlocker: blocker}, Cause: busy}
}

func TestFailureReasonMaintenanceDoesNotInventQueueActivity(t *testing.T) {
	// Typed historical cleanup failures remain faults after resource custody ends.
	cleanup := &taskdir.LifetimeOwnerCleanupError{}
	if !taskdir.CleanupFault(cleanup) {
		t.Fatal("fixture lost the typed storage cleanup fault")
	}
	for _, fixture := range []struct {
		name, activity string
		busy, fault    error
		faultInside    bool
	}{
		{"closure_group_busy", "none", grouprecord.ErrGroupMigrationBusy, nil, false},
		{"closure_supervisor_busy", "none", pueue.ErrPrivateSupervisorMigrationBusy, nil, false},
		{"identity_fault", "none", grouprecord.ErrGroupMigrationBusy, taskfault.ErrIdentityMismatch, false},
		{"storage_fault_with_queue_activity", "present", pueue.ErrPrivateSupervisorMigrationBusy, os.ErrPermission, false},
		{"storage_fault_inside_assessment", "none", grouprecord.ErrGroupMigrationBusy, os.ErrPermission, true},
		{"cleanup_fault", "none", grouprecord.ErrGroupMigrationBusy, cleanup, false},
		{"canceled", "none", grouprecord.ErrGroupMigrationBusy, context.Canceled, false},
		{"deadline", "none", grouprecord.ErrGroupMigrationBusy, context.DeadlineExceeded, false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			diagnostic := maintenanceFailureReasonFixture(fixture.activity, fixture.busy)
			var cause error = diagnostic
			if fixture.faultInside {
				diagnostic.Cause = errors.Join(fixture.busy, fixture.fault)
			} else if fixture.fault != nil {
				cause = errors.Join(diagnostic, fixture.fault)
			}
			if got := FailureReason(cause); got == "active_work" {
				t.Errorf("maintenance assessment %+v and fault %v became queue activity", diagnostic.Assessment, fixture.fault)
			}
			if !errors.Is(cause, fixture.busy) || (fixture.fault != nil && !errors.Is(cause, fixture.fault)) {
				t.Fatal("reason projection lost a cause from the error graph")
			}
			var retained *maintenancepolicy.MaintenanceError
			if !errors.As(cause, &retained) || retained != diagnostic {
				t.Fatal("reason projection lost the exact typed maintenance assessment")
			}
		})
	}
}

func TestFailureReasonMaintenanceQueueActivityKeepsLegacyCompatibility(t *testing.T) {
	activity := maintenancepolicy.QueueActivity([]queuestatus.Job{{ID: 7, State: queueprotocol.StateRunning}})
	if activity != "present" || infrapreparation.PreparationReasonActiveWork.Validate() != nil {
		t.Fatal("fixture requires positive queue activity and the existing active_work recovery reason")
	}
	for _, legacy := range []bool{false, true} {
		diagnostic := maintenanceFailureReasonFixture(activity, pueue.ErrPrivateSupervisorMigrationBusy)
		var cause error = diagnostic
		if legacy {
			cause = &recoveryfault.PrivateRecoveryError{ReasonCode: string(infrapreparation.PreparationReasonActiveWork), Err: diagnostic}
		}
		if got := FailureReason(cause); got != "active_work" {
			t.Errorf("positive queue activity lost its existing reason: legacy=%t got=%q", legacy, got)
		}
	}
}

func TestFailureReasonMaintenanceLegacyQueueReasonCannotHideFault(t *testing.T) {
	if infrapreparation.PreparationReasonActiveWork.Validate() != nil {
		t.Fatal("fixture requires the existing active_work recovery reason")
	}
	diagnostic := maintenanceFailureReasonFixture("present", pueue.ErrPrivateSupervisorMigrationBusy)
	recovery := &recoveryfault.PrivateRecoveryError{ReasonCode: string(infrapreparation.PreparationReasonActiveWork), Err: diagnostic}
	mixed := errors.Join(recovery, os.ErrPermission)
	if got := FailureReason(mixed); got == "active_work" {
		t.Error("legacy recovery reason hid an independent storage fault")
	}
	if !errors.Is(mixed, os.ErrPermission) || !errors.Is(mixed, pueue.ErrPrivateSupervisorMigrationBusy) {
		t.Fatal("legacy reason projection lost joined causes")
	}
}

func TestFailureReasonNamesOnlyAPureStartInProgress(t *testing.T) {
	contention := fmt.Errorf("prepare supervisor: %w", startcontention.InProgress(task.ErrLockBusy))
	if got := FailureReason(contention); got != string(infrapreparation.PreparationReasonSupervisorStartInProgress) {
		t.Fatalf("start in progress reason = %q", got)
	}
	for name, err := range map[string]error{
		"another busy lock": task.ErrLockBusy,
		"cleanup fault":     errors.Join(contention, errors.New("close failed")),
		"failed proof":      errors.Join(contention, prooferr.ErrUncertainDurability),
	} {
		if got := FailureReason(err); got != "" {
			t.Fatalf("%s reason = %q, want none", name, got)
		}
	}
}
