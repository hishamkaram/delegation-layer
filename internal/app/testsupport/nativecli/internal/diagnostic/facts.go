package diagnostic

import (
	"context"
	"errors"
	"fmt"
	"slices"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/nativecli/internal/restartreply"
	upgradestartreview "github.com/hishamkaram/delegation-layer/internal/app/upgradecommand/startreview"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

func OwnerFailure(root string, ready controlresponse.Envelope, code int, err error) string {
	control := ready.SupervisorControl
	facts := fmt.Sprintf("public ensure-owner: exit=%d ready=%t root_match=%t control=%t envelope_valid=%t error=%t",
		code, ready.Status == "owner_ready", root == ready.RootID && recordid.ValidateRootID(root) == nil, control != nil,
		ready.Command == "supervisor" && ready.SchemaVersion == commandoutput.SchemaVersion,
		ready.Error != "" || ready.ErrorTruncated || ready.Failure != nil || ready.ControlFact != nil)
	if err != nil {
		facts += " cause=" + ErrorClass(err)
	}
	if control == nil {
		return facts
	}
	state := runtimeRestartCLIPublicValue(control.State, slices.Contains([]string{"blocked", "unavailable", "ready", "migrated", "upgrade_prepared"}, control.State))
	next := runtimeRestartCLIPublicValue(control.NextAction, slices.Contains([]string{"repeat_supervisor_ensure_owner", "stop_and_report", "run_supervisor_migrate", "install_then_complete_upgrade", "retry_dispatch", "inspect_supervisor_status"}, control.NextAction))
	reason := runtimeRestartCLIOwnerReason(control.ReasonCode)
	return fmt.Sprintf("%s state=%s next=%s reason=%s blocker=%t client_failures=%t upgrade=%t restart=%t migration=%t action_match=%t",
		facts, state, next, reason, control.FirstBlocker != nil, len(control.ClientFailures) > 0,
		control.Upgrade != nil, control.RuntimeRestart != nil, control.MigrationPhase != "", control.Action == "ensure-owner")
}

// Upgrade accepts arbitrary reason tokens on the wire. Only report known
// public codes, including busy responses outside the preparation vocabulary.
func runtimeRestartCLIOwnerReason(reason string) string {
	switch reason {
	case "":
		return "missing"
	case "owner_busy", "owner_refresh_busy", "inspection_edge_pending", "current_admission_busy",
		"upgrade_operation_mismatch", "upgrade_context_invalid", "upgrade_preflight_failed",
		"initial_preparation_failed", supervisormaintenance.MaintenanceDeadlineReason:
		return reason
	}
	if infrapreparation.PreparationReason(reason).Validate() == nil || upgradestartreview.StartRequiresReview(reason) {
		return reason
	}
	return "redacted"
}

func ErrorClass(err error) string {
	for _, match := range []struct {
		cause error
		name  string
	}{
		{context.Canceled, "canceled"},
		{context.DeadlineExceeded, "deadline"},
		{infraprotocol.ErrOwnerIncompatible, "owner_incompatible"},
		{infraorigin.ErrIdentity, "identity"},
		{pueue.ErrExecutionTargetUnverified, "target_unverified"},
		{infraprotocol.ErrOwnerRequest, "owner_request"},
		{task.ErrLockBusy, "lock_busy"},
	} {
		if errors.Is(err, match.cause) {
			return match.name
		}
	}
	if err != nil {
		return "unclassified"
	}
	return "ok"
}

// Failure facts expose only closed public values and identity comparisons.
// Response messages, stderr, paths and startup tokens remain private.
func RestartFailure(rootID string, original infrarestart.RuntimeRestartReference, response controlresponse.Envelope, cause error) RestartFacts {
	facts := RestartFacts{
		PublicCause: ErrorClass(cause), Action: "missing", State: "missing", Next: "missing", Reason: "missing", Phase: "missing",
		SchemaValid: response.SchemaVersion == commandoutput.SchemaVersion, CommandValid: response.Command == "supervisor",
		RootMatches: response.RootID == rootID && recordid.ValidateRootID(response.RootID) == nil,
	}
	control := response.SupervisorControl
	if control == nil {
		return facts
	}
	facts.ControlPresent = true
	facts.Action = runtimeRestartCLIPublicValue(control.Action, control.Action == "restart")
	facts.State = runtimeRestartCLIPublicValue(control.State, slices.Contains([]string{"pending", "blocked", "restarted", "unavailable"}, control.State))
	facts.Next = runtimeRestartCLIPublicValue(control.NextAction, slices.Contains([]string{"repeat_same_restart", "retry_later", "stop_and_report", "none"}, control.NextAction))
	facts.Reason = runtimeRestartCLIPublicValue(control.ReasonCode, infrapreparation.PreparationReason(control.ReasonCode).Validate() == nil)
	report := control.RuntimeRestart
	if report == nil {
		return facts
	}
	facts.ReportPresent = true
	facts.Phase = runtimeRestartCLIPublicValue(string(report.Phase), slices.Contains([]infrarestart.RuntimeRestartPhase{
		infrarestart.RuntimeRestartRequested, infrarestart.RuntimeRestartShutdownPending, infrarestart.RuntimeRestartDaemonClosed,
		infrarestart.RuntimeRestartSuccessorAccepted, infrarestart.RuntimeRestartReady,
	}, report.Phase))
	from, err := infrarestart.ParseRuntimeRestartReference(report.FromStartup)
	facts.FromMatches = err == nil && from == original
	facts.ReportValid = restartreply.Validate(original, *report) == nil
	return facts
}

type RestartFacts struct {
	PublicCause, Action, State, Next, Reason, Phase        string
	SchemaValid, CommandValid, RootMatches, ControlPresent bool
	ReportPresent, FromMatches, ReportValid                bool
}

func runtimeRestartCLIPublicValue(value string, valid bool) string {
	if value == "" {
		return "missing"
	}
	if valid {
		return value
	}
	return "invalid"
}
