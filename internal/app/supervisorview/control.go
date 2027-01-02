package supervisorview

import (
	"errors"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	supervisormaintenance "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/entryrefusal"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/rootrefusal"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"
)

func New(action string) controlresponse.Envelope {
	response := controlresponse.New("supervisor")
	response.SupervisorControl = &controlresponse.SupervisorControl{
		Action: action, State: "unknown", LegacyReachability: "unknown",
		ActiveWork: "unknown", NextAction: "stop_and_report", MigrationReadiness: "unknown",
	}
	return response
}

func Failure(response controlresponse.Envelope, message string, code int) (controlresponse.Envelope, int, error) {
	markFailure(&response, message)
	return response, code, errors.New(message)
}

func markFailure(response *controlresponse.Envelope, message string) {
	response.Error = message
	if response.SupervisorControl != nil && response.SupervisorControl.State == "unknown" {
		response.SupervisorControl.State = "unavailable"
	}
}

func Cause(response controlresponse.Envelope, message string, cause error, code int) (controlresponse.Envelope, int, error) {
	markFailure(&response, message)
	err := supervisorfailure.Public(message, cause)
	if control := response.SupervisorControl; control != nil {
		control.ReasonCode = supervisorfailure.ReasonCode(cause)
		if startcontention.Only(cause) {
			control.NextAction = "retry_later"
		}
		if control.FirstBlocker == nil && entryrefusal.Of(cause) != nil {
			control.FirstBlocker = supervisormaintenance.RuntimeMaintenanceBlocker(cause, false)
		}
	}
	return response, code, err
}

// RootCause reports a state root that could not be opened.
func RootCause(response controlresponse.Envelope, message string, cause error) (controlresponse.Envelope, int, error) {
	if refused := rootrefusal.Of(cause); refused != nil {
		markFailure(&response, refused.Error())
		if response.SupervisorControl != nil {
			response.SupervisorControl.ReasonCode = refused.ReasonCode
		}
		return response, 1, refused
	}
	return Cause(response, message, cause, 1)
}

// Maintenance reports a failed ordinary maintenance
// observation. A marked interruption is projected locally with its own reason;
// a deadline may be repeated as the same observation, cancellation may not.
func Maintenance(response controlresponse.Envelope, message string, cause error) (controlresponse.Envelope, int, error) {
	response, code, err := Cause(response, message, cause, 1)
	control := response.SupervisorControl
	if reason, interrupted := supervisormaintenance.MaintenanceObservationInterrupted(cause); interrupted && control != nil {
		control.ReasonCode, control.NextAction = reason, "stop_and_report"
		if reason == supervisormaintenance.MaintenanceDeadlineReason {
			control.NextAction = "retry_later"
		}
	}
	return response, code, err
}
