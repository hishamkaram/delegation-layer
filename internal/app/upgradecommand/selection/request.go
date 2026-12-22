package selection

import (
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
)

func Request(a commandinput.Values) infraupgrade.UpgradeRequest {
	request := infraupgrade.UpgradeRequest{Action: infraupgrade.UpgradeEnsure}
	if RefreshOnly(a) {
		request.Action = infraupgrade.UpgradeStatus
	}
	if a.SupervisorPrepareUpgrade {
		request.Action = infraupgrade.UpgradePrepare
	}
	if a.SupervisorCompleteUpgrade != "" {
		request.Action = infraupgrade.UpgradeComplete
		request.OperationID = infraupgrade.UpgradeOperationID(a.SupervisorCompleteUpgrade)
	}
	if a.SupervisorAbandonUpgrade != "" {
		request.Action = infraupgrade.UpgradeAbandon
		request.OperationID = infraupgrade.UpgradeOperationID(a.SupervisorAbandonUpgrade)
	}
	return request
}

func RefreshOnly(a commandinput.Values) bool {
	return a.SupervisorRefreshOwner && !a.SupervisorPrepareUpgrade && a.SupervisorCompleteUpgrade == "" && a.SupervisorAbandonUpgrade == ""
}
