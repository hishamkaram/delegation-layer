package policy

import (
	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"
	"github.com/hishamkaram/delegation-layer/internal/app/supervisorupgrade"
	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/commandcapture"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
)

type DriverError string

func (e DriverError) Error() string { return string(e) }

const (
	errColdUpgradeResponseUnavailable DriverError = "response unavailable or not clean"
	errColdUpgradeOperationChanged    DriverError = "operation invalid or changed"
	errColdUpgradeBlocked             DriverError = "public control did not permit repetition"
)

func Decide(root, operation string, phase infraupgrade.UpgradePhase, command commandcapture.Result) (supervisorupgrade.Response, bool, error) {
	if !coldUpgradeCommandIsClean(root, command) {
		return supervisorupgrade.Response{}, false, errColdUpgradeResponseUnavailable
	}
	control := command.Response.SupervisorControl
	view := *control.Upgrade
	if _, err := infraupgrade.ParseUpgradeOperationID(view.OperationID); err != nil || operation != "" && view.OperationID != operation {
		return supervisorupgrade.Response{}, false, errColdUpgradeOperationChanged
	}
	if command.Code == 0 && view.Phase == string(phase) {
		return view, false, nil
	}
	if command.Code == 3 && control.NextAction == "repeat_supervisor_ensure_owner" && coldUpgradeRepeatableReason(control.ReasonCode) {
		return view, true, nil
	}
	return supervisorupgrade.Response{}, false, errColdUpgradeBlocked
}

func coldUpgradeCommandIsClean(root string, command commandcapture.Result) bool {
	response := command.Response
	return command.Err == nil && response.Error == "" && !response.ErrorTruncated &&
		response.SchemaVersion == commandoutput.SchemaVersion && response.Command == "supervisor" && response.RootID == root &&
		response.ControlFact == nil && response.Failure == nil &&
		response.SupervisorControl != nil && response.SupervisorControl.Upgrade != nil
}

func coldUpgradeRepeatableReason(reason string) bool {
	return reason == "predecessor_custody_unavailable" || reason == "predecessor_wait_pending"
}
