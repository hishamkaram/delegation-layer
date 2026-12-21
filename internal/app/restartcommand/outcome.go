package restartcommand

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	supervisordiagnostic "github.com/hishamkaram/delegation-layer/internal/supervisor/diagnostic"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/waitcustody"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Finish(response controlresponse.Envelope, from infrarestart.RuntimeRestartReference, report infrarestart.RuntimeRestartReport, cause error) (controlresponse.Envelope, int, error) {
	control := response.SupervisorControl
	if report != (infrarestart.RuntimeRestartReport{}) {
		if err := report.Validate(); err != nil || report.From != from.Startup {
			return supervisorview.Cause(response, "restart observation could not be validated", prooferr.Classify(infraorigin.ErrIdentity, cause, err), 1)
		}
		control.RuntimeRestart.Phase = report.Phase
		if report.Successor != (infrastartup.StartupReference{}) {
			token, err := infrarestart.FormatRuntimeRestartReference(infrarestart.RuntimeRestartReference{RootID: from.RootID, Startup: report.Successor})
			if err != nil {
				return supervisorview.Cause(response, "restart successor could not be validated", errors.Join(cause, err), 1)
			}
			control.RuntimeRestart.SuccessorStartup = token
		}
	}
	if cause != nil {
		return finishRuntimeRestartFailure(response, report, cause)
	}
	control.State, control.NextAction = "pending", "repeat_same_restart"
	if report.Phase == infrarestart.RuntimeRestartReady {
		control.State, control.NextAction = "restarted", "none"
		return response, 0, nil
	}
	return response, 3, nil
}

func finishRuntimeRestartFailure(response controlresponse.Envelope, report infrarestart.RuntimeRestartReport, cause error) (controlresponse.Envelope, int, error) {
	control := response.SupervisorControl
	control.ReasonCode = supervisordiagnostic.FailureReason(cause)
	public := supervisorfailure.Public("runtime restart did not complete; retain the original startup token and inspect this operation", cause)
	var retained interface{ RetainsResidentCleanup() }
	if errors.As(cause, &retained) || taskdir.CleanupHasRetainedStore(cause) {
		commandfailure.Set(&response, public)
		return response, 1, public
	}
	if runtimeRestartCustodyRefusedOnly(report, cause) {
		control.State, control.NextAction = "unavailable", "stop_and_report"
		commandfailure.Set(&response, public)
		return response, 1, public
	}
	if runtimeRestartPendingOnly(report, cause) {
		control.State, control.NextAction = "pending", "repeat_same_restart"
		return response, 3, public
	}
	if prooferr.AllErrorCauses(cause, func(leaf error) bool {
		return prooferr.ExactCause(leaf, supervisormaintenance.ErrRuntimeQuiescenceBusy) || prooferr.ExactCause(leaf, infraprotocol.ErrOwnerBusy) || prooferr.ExactCause(leaf, task.ErrLockBusy)
	}) {
		control.State, control.NextAction = "blocked", "retry_later"
		return response, 3, public
	}
	commandfailure.Set(&response, public)
	return response, 1, public
}

// The public exit policy requires an accepted nonterminal report and an exact
// pending marker. A bare deadline, opaque failure or hard cause is not pending.
func runtimeRestartPendingOnly(report infrarestart.RuntimeRestartReport, cause error) bool {
	if report == (infrarestart.RuntimeRestartReport{}) || report.Phase == infrarestart.RuntimeRestartReady {
		return false
	}
	marked := false
	safe := prooferr.AllErrorCauses(cause, func(leaf error) bool {
		if prooferr.ExactCause(leaf, restartstate.ErrPrivateRuntimeRestartPending) || prooferr.ExactCause(leaf, infraprotocol.ErrOwnerPending) {
			marked = true
			return true
		}
		return prooferr.ExactCause(leaf, context.DeadlineExceeded) || prooferr.ExactCause(leaf, context.Canceled) || prooferr.ExactCause(leaf, queueprotocol.ErrInFlight)
	})
	return safe && marked
}

// A custody refusal precedes acceptance: no report exists and its only leaf is
// the exact custody sentinel. Joined faults keep the generic failure graph.
func runtimeRestartCustodyRefusedOnly(report infrarestart.RuntimeRestartReport, cause error) bool {
	if report != (infrarestart.RuntimeRestartReport{}) || supervisordiagnostic.FailureReason(cause) != string(infrapreparation.PreparationReasonRuntimeRestartCustodyUnavailable) {
		return false
	}
	return waitcustody.Only(cause)
}
