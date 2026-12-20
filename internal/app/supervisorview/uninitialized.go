package supervisorview

import (
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
)

func NotInitialized(response controlresponse.Envelope) (controlresponse.Envelope, int, error) {
	response.SupervisorControl.State = "not_initialized"
	response.SupervisorControl.LegacyReachability = "not_present"
	response.SupervisorControl.ActiveWork = "none"
	response.SupervisorControl.MigrationReadiness = "clear"
	response.SupervisorControl.NextAction = "none"
	return response, 0, nil
}
