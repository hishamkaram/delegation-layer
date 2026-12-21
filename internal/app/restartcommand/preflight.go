package restartcommand

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorview"
	supervisordiagnostic "github.com/hishamkaram/delegation-layer/internal/supervisor/diagnostic"
	infraclient "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/client"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"

	"github.com/hishamkaram/delegation-layer/internal/app/runtimerestart"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"

	"github.com/hishamkaram/delegation-layer/internal/pueue/restartview"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Observe reads the journal before custody and never requests a restart.
func Observe(ctx context.Context, root string, reader *taskdir.ReadOnlyStore, response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	pending, err := restartview.Pending(ctx, root)
	if err != nil {
		return supervisorview.Cause(response, "restart journal could not be observed", err, 1)
	}
	observed, cause := infraclient.ReadRuntimeRestartPreflight(ctx, reader, infrastartup.StartupReference{})
	if observed == (infrarestart.RuntimeRestartPreflight{}) && cause == nil {
		return supervisorview.Cause(response, "restart custody observation is missing", infraorigin.ErrIdentity, 1)
	}
	if observed != (infrarestart.RuntimeRestartPreflight{}) {
		if err = observed.Validate(); err != nil {
			return supervisorview.Cause(response, "restart custody observation could not be validated", errors.Join(cause, err), 1)
		}
		token, formatErr := infrarestart.FormatRuntimeRestartReference(observed.From)
		if formatErr != nil {
			return supervisorview.Cause(response, "restart startup could not be validated", errors.Join(cause, formatErr), 1)
		}
		response.SupervisorControl.RuntimeRestart = &runtimerestart.Response{FromStartup: token, Custody: observed.Custody, ObservedAt: observed.ObservedAt, OperationPending: pending}
	}
	if cause != nil {
		response.SupervisorControl.ReasonCode = supervisordiagnostic.FailureReason(cause)
		public := supervisorfailure.Public("restart custody could not be established; no restart was requested", cause)
		commandfailure.Set(&response, public)
		return response, 1, public
	}
	response.SupervisorControl.State = "restart_preflight"
	if pending {
		response.SupervisorControl.State = "restart_pending"
	}
	response.SupervisorControl.NextAction = runtimeRestartPreflightNextAction(observed.Custody, pending)
	response.SupervisorControl.ReasonCode = runtimeRestartPreflightReason(observed.Custody, pending)
	return response, 0, nil
}

// A pending operation keeps its original intent, so only a fresh restart
// that would be refused names the custody reason.
func runtimeRestartPreflightReason(custody infrarestart.RuntimeRestartCustody, pending bool) string {
	if custody == infrarestart.RuntimeRestartCustodyUnavailable && !pending {
		return string(infrapreparation.PreparationReasonRuntimeRestartCustodyUnavailable)
	}
	return ""
}

func runtimeRestartPreflightNextAction(custody infrarestart.RuntimeRestartCustody, pending bool) string {
	if pending {
		return "repeat_original_restart"
	}
	if custody == infrarestart.RuntimeRestartCustodyAvailable {
		return "explicit_restart"
	}
	return "stop_and_report"
}
