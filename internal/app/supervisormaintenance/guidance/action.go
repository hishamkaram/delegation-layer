package guidance

import (
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
)

func ApplyGuidance(control *controlresponse.SupervisorControl) {
	if control != nil && control.FirstBlocker != nil && control.MigrationReadiness != "clear" {
		control.NextAction = control.FirstBlocker.NextAction
	}
}
