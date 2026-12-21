package supervisorfixture

import (
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
)

func MigrationResponse() controlresponse.Envelope {
	response := controlresponse.New("supervisor")
	response.SupervisorControl = &controlresponse.SupervisorControl{
		Action:             "migrate",
		State:              "unknown",
		LegacyReachability: "unknown",
		ActiveWork:         "unknown",
		NextAction:         "stop_and_report",
	}
	return response
}
