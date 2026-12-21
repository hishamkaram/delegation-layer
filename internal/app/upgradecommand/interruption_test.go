package upgradecommand_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/responsejson"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	maintenancecore "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	upgradeclientfailure "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/clientfailure"
	upgradeoutcome "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/outcome"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"

	"github.com/hishamkaram/delegation-layer/internal/app/predecessor"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func markedMaintenanceInterruption(reason string, cause error) error {
	return &maintenancecore.MaintenanceInterruptedError{Reason: reason, Cause: errors.Join(maintenancecore.ErrRuntimeQuiescenceBusy, task.ErrLockBusy, cause)}
}

type projectedSupervisorControl struct {
	SupervisorControl struct {
		ReasonCode string `json:"reason_code"`
		NextAction string `json:"next_action"`
	} `json:"supervisor_control"`
}

func projectSupervisorControl(t *testing.T, result controlresponse.Envelope, resultErr error) projectedSupervisorControl {
	t.Helper()
	var output bytes.Buffer
	if err := responsejson.WriteResponse(&output, "supervisor", &result, resultErr); err != nil {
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
		{"marked deadline", markedMaintenanceInterruption(maintenancecore.MaintenanceDeadlineReason, context.DeadlineExceeded), maintenancecore.MaintenanceDeadlineReason, "retry_later"},
		{"marked cancellation", markedMaintenanceInterruption(maintenancecore.MaintenanceCanceledReason, context.Canceled), maintenancecore.MaintenanceCanceledReason, "stop_and_report"},
		{"unmarked deadline", context.DeadlineExceeded, "", "stop_and_report"},
		{"marked deadline with fault", errors.Join(markedMaintenanceInterruption(maintenancecore.MaintenanceDeadlineReason, context.DeadlineExceeded), os.ErrPermission), "", "stop_and_report"},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			result, code, resultErr := supervisorview.Maintenance(supervisorview.New("status"), "supervisor maintenance observation failed", fixture.cause)
			projected := projectSupervisorControl(t, result, resultErr).SupervisorControl
			if code != 1 || projected.NextAction != fixture.next || fixture.reason != "" && projected.ReasonCode != fixture.reason || fixture.reason == "" && projected.ReasonCode == maintenancecore.MaintenanceDeadlineReason {
				t.Fatalf("code=%d projected=%+v", code, projected)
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
		{maintenancecore.MaintenanceDeadlineReason, "repeat_supervisor_ensure_owner"},
		{"", "stop_and_report"},
	} {
		outcome := infraupgrade.UpgradeOutcome{Condition: infraupgrade.UpgradeTimeout, ReasonCode: fixture.reason, Preflight: infraupgrade.UpgradePreflight{State: infraupgrade.UpgradePreflightPassed}}
		if err := outcome.Validate(); err != nil {
			t.Fatalf("fixture outcome invalid: %v", err)
		}
		result, code, resultErr := upgradeoutcome.Finish(commandinput.Values{}, supervisorview.New("ensure-owner"), outcome, nil)
		projected := projectSupervisorControl(t, result, resultErr).SupervisorControl
		if code != 1 || projected.NextAction != fixture.next || projected.ReasonCode != fixture.reason {
			t.Fatalf("reason %q: code=%d projected=%+v", fixture.reason, code, projected)
		}
	}
}

func TestUpgradePredecessorNamesMarkedInterruption(t *testing.T) {
	for _, fixture := range []struct {
		cause  error
		reason predecessor.Cause
	}{
		{markedMaintenanceInterruption(maintenancecore.MaintenanceDeadlineReason, context.DeadlineExceeded), predecessor.Deadline},
		{markedMaintenanceInterruption(maintenancecore.MaintenanceCanceledReason, context.Canceled), predecessor.Cancelled},
	} {
		state, reason := predecessor.Disposition(fixture.cause)
		if state != predecessor.Failed || reason != fixture.reason {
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
			result, code, resultErr := supervisorview.New("ensure-owner"), 1, errors.New("supervisor upgrade timed out")
			result.SupervisorControl.ReasonCode = maintenancecore.MaintenanceDeadlineReason
			result.SupervisorControl.NextAction = "repeat_supervisor_ensure_owner"
			result, code, resultErr = upgradeclientfailure.CloseStore(result, code, resultErr, false, func() error { return fixture.closeErr })
			if got := result.SupervisorControl.NextAction; got != fixture.next {
				t.Fatalf("next_action = %q, want %q", got, fixture.next)
			}
			if fixture.closeErr != nil && (code != 1 || !errors.Is(resultErr, fixture.closeErr)) {
				t.Fatalf("cleanup fault was not retained: code=%d err=%v", code, resultErr)
			}
		})
	}
}
