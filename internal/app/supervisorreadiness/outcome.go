package supervisorreadiness

import (
	"errors"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/pueue/recoveryfault"
)

// A ready endpoint needs migration only for logical drift. Active legacy work
// must finish before the operator can take that explicit transition.
func NextAction(drift bool, activeWork string) string {
	if !drift {
		return "none"
	}
	if activeWork == "present" {
		return "wait_for_legacy_work"
	}
	return "run_supervisor_migrate"
}

// Unavailable presents a failed or negative readiness probe.
// Status only observes a refusal; dispatch or migrate owns its closure.
func Unavailable(response controlresponse.Envelope, drift, historical bool, readyErr error) (controlresponse.Envelope, int, error) {
	response.SupervisorControl.State = State(drift, false)
	response.SupervisorControl.LegacyReachability = "unreachable"
	response.SupervisorControl.ActiveWork = "unknown"
	response.SupervisorControl.NextAction = "run_supervisor_migrate"
	switch {
	case readyErr == nil && historical:
		response.SupervisorControl.ReasonCode = "historical_target_not_ready"
		response.SupervisorControl.NextAction = "stop_and_report"
		cause := &recoveryfault.PrivateRecoveryError{
			ReasonCode: "historical_target_not_ready",
			Err:        errors.Join(queueprotocol.ErrPrivateSupervisorMigrationRequired, pueue.ErrHistoricalTargetNotReady),
		}
		return response, 1, supervisorfailure.Public("The historical supervisor is unreachable.", cause)
	case errors.Is(readyErr, pueue.ErrPrivateEndpointRefused):
		return response, 1, supervisorfailure.Fixed("private supervisor is unreachable", readyErr)
	case readyErr != nil:
		response.SupervisorControl.LegacyReachability = "incompatible"
		return response, 1, errors.New("private supervisor could not be verified")
	default:
		return response, 1, errors.New("private supervisor is unreachable")
	}
}

func State(drift, ready bool) string {
	if drift {
		return "legacy_present"
	}
	if ready {
		return "ready"
	}
	return "unavailable"
}

func Legacy(response controlresponse.Envelope, migrated, currentMatches, currentReady bool, currentErr error) (controlresponse.Envelope, int, error, bool) {
	if currentMatches && currentErr != nil {
		response.SupervisorControl.State = "unavailable"
		response.SupervisorControl.LegacyReachability = "incompatible"
		response.SupervisorControl.ActiveWork = "unknown"
		response.SupervisorControl.NextAction = "stop_and_report"
		err := errors.New("private supervisor could not be verified")
		if errors.Is(currentErr, pueue.ErrPrivateEndpointRefused) {
			response.SupervisorControl.LegacyReachability = "unreachable"
			err = supervisorfailure.Fixed("private supervisor is unreachable", currentErr)
		}
		return response, 1, err, true
	}
	if migrated && currentMatches && currentReady {
		response.SupervisorControl.State = "migrated"
		response.SupervisorControl.LegacyReachability = "completed"
		response.SupervisorControl.MigrationPhase = "complete"
		response.SupervisorControl.NextAction = "none"
		return response, 0, nil, true
	}
	if currentReady {
		response.SupervisorControl.State = "ready"
		response.SupervisorControl.LegacyReachability = "ready"
		response.SupervisorControl.NextAction = "none"
		if migrated {
			response.SupervisorControl.State = "migrated"
			response.SupervisorControl.LegacyReachability = "completed"
			response.SupervisorControl.MigrationPhase = "complete"
			return response, 0, nil, true
		}
		return response, 0, nil, true
	} else {
		response.SupervisorControl.State = "legacy_present"
		response.SupervisorControl.NextAction = "run_supervisor_migrate"
	}
	return controlresponse.Envelope{}, 0, nil, false
}
