package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/supervisor"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func markedMaintenanceInterruption(reason string, cause error) error {
	return &supervisor.MaintenanceInterruptedError{Reason: reason, Cause: errors.Join(supervisor.ErrRuntimeQuiescenceBusy, task.ErrLockBusy, cause)}
}

type projectedSupervisorControl struct {
	SupervisorControl struct {
		ReasonCode string `json:"reason_code"`
		NextAction string `json:"next_action"`
	} `json:"supervisor_control"`
}

func projectSupervisorControl(t *testing.T, result commandResult) projectedSupervisorControl {
	t.Helper()
	var output bytes.Buffer
	if err := writeJSONResponse(&output, "supervisor", &result.response, result.err); err != nil {
		t.Fatal(err)
	}
	var projected projectedSupervisorControl
	if err := json.Unmarshal(output.Bytes(), &projected); err != nil {
		t.Fatal(err)
	}
	return projected
}

// A deadline-only maintenance observation is repeatable; cancellation, an
// unmarked deadline and a deadline joined to a fault are not.
func TestSupervisorMaintenanceGuidanceRetriesOnlyMarkedDeadline(t *testing.T) {
	for _, fixture := range []struct {
		name         string
		cause        error
		reason, next string
	}{
		{"marked deadline", markedMaintenanceInterruption(supervisor.MaintenanceDeadlineReason, context.DeadlineExceeded), supervisor.MaintenanceDeadlineReason, "retry_later"},
		{"marked cancellation", markedMaintenanceInterruption(supervisor.MaintenanceCanceledReason, context.Canceled), supervisor.MaintenanceCanceledReason, "stop_and_report"},
		{"unmarked deadline", context.DeadlineExceeded, "", "stop_and_report"},
		{"marked deadline with fault", errors.Join(markedMaintenanceInterruption(supervisor.MaintenanceDeadlineReason, context.DeadlineExceeded), os.ErrPermission), "", "stop_and_report"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			result := failedSupervisorMaintenance(newSupervisorCommandResponse("status"), "supervisor maintenance observation failed", fixture.cause)
			projected := projectSupervisorControl(t, result).SupervisorControl
			if result.code != 1 || projected.NextAction != fixture.next || fixture.reason != "" && projected.ReasonCode != fixture.reason || fixture.reason == "" && projected.ReasonCode == supervisor.MaintenanceDeadlineReason {
				t.Fatalf("code=%d projected=%+v", result.code, projected)
			}
		})
	}
}

// The owner's verified pre-handover maintenance deadline resumes the same
// ensure-owner request; any other timeout keeps stop_and_report.
func TestSupervisorUpgradeTimeoutRepeatsOnlyMaintenanceDeadline(t *testing.T) {
	for _, fixture := range []struct {
		reason, next string
	}{
		{supervisor.MaintenanceDeadlineReason, "repeat_supervisor_ensure_owner"},
		{"", "stop_and_report"},
	} {
		outcome := infrastructure.UpgradeOutcome{Condition: infrastructure.UpgradeTimeout, ReasonCode: fixture.reason, Preflight: infrastructure.UpgradePreflight{State: infrastructure.UpgradePreflightPassed}}
		if err := outcome.Validate(); err != nil {
			t.Fatalf("fixture outcome invalid: %v", err)
		}
		result := finishSupervisorUpgrade(Arguments{}, newSupervisorCommandResponse("ensure-owner"), outcome, nil)
		projected := projectSupervisorControl(t, result).SupervisorControl
		if result.code != 1 || projected.NextAction != fixture.next || projected.ReasonCode != fixture.reason {
			t.Fatalf("reason %q: code=%d projected=%+v", fixture.reason, result.code, projected)
		}
	}
}

func TestUpgradePredecessorNamesMarkedInterruption(t *testing.T) {
	for _, fixture := range []struct {
		cause  error
		reason SupervisorUpgradePredecessorCause
	}{
		{markedMaintenanceInterruption(supervisor.MaintenanceDeadlineReason, context.DeadlineExceeded), upgradePredecessorDeadline},
		{markedMaintenanceInterruption(supervisor.MaintenanceCanceledReason, context.Canceled), upgradePredecessorCancelled},
	} {
		state, reason := upgradePredecessorDisposition(fixture.cause)
		if state != upgradePredecessorFailed || reason != fixture.reason {
			t.Fatalf("cause %v disposition=%s/%s", fixture.cause, state, reason)
		}
	}
}

// A store cleanup fault after a verified maintenance timeout invalidates the
// retry guidance selected before cleanup; a clean close keeps it.
func TestSupervisorUpgradeCleanupFaultReplacesRetryGuidance(t *testing.T) {
	for name, fixture := range map[string]struct {
		closeErr error
		next     string
	}{
		"clean close":   {nil, "repeat_supervisor_ensure_owner"},
		"cleanup fault": {errors.New("fixture store close fault"), "stop_and_report"},
	} {
		t.Run(name, func(t *testing.T) {
			result := commandResult{response: newSupervisorCommandResponse("ensure-owner"), code: 1, err: errors.New("supervisor upgrade timed out")}
			result.response.SupervisorControl.ReasonCode = supervisor.MaintenanceDeadlineReason
			result.response.SupervisorControl.NextAction = "repeat_supervisor_ensure_owner"
			finishSupervisorUpgradeStore(&result, false, func() error { return fixture.closeErr })
			if got := result.response.SupervisorControl.NextAction; got != fixture.next {
				t.Fatalf("next_action = %q, want %q", got, fixture.next)
			}
			if fixture.closeErr != nil && (result.code != 1 || !errors.Is(result.err, fixture.closeErr)) {
				t.Fatalf("cleanup fault was not retained: code=%d err=%v", result.code, result.err)
			}
		})
	}
}
