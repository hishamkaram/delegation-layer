package clientfailure

import (
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"

	"github.com/hishamkaram/delegation-layer/internal/app/supervisorfailure"
)

func AttachPrecontact(control *controlresponse.SupervisorControl, prior error) {
	if prior == nil || control == nil || len(control.ClientFailures) != 0 {
		return
	}
	cause := infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientRecords, false, prior)
	control.ClientFailures = supervisorfailure.UpgradeClientFailures(cause)
}

func appendFailures(control *controlresponse.SupervisorControl, cause error) {
	for _, entry := range supervisorfailure.UpgradeClientFailures(cause) {
		if !slices.Contains(control.ClientFailures, entry) {
			control.ClientFailures = append(control.ClientFailures, entry)
		}
	}
}

func CloseStore(result controlresponse.Envelope, code int, prior error, precontact bool, closeStore func() error) (controlresponse.Envelope, int, error) {
	if precontact {
		AttachPrecontact(result.SupervisorControl, prior)
	}
	cleanupErr := infraupgrade.WrapUpgradeClientFailure(infraupgrade.UpgradeClientPrepare, infraupgrade.UpgradeClientCleanup, false, closeStore())
	result, code, prior = commandfailure.AfterClose(result, code, prior, cleanupErr)
	if cleanupErr != nil && result.SupervisorControl != nil {
		appendFailures(result.SupervisorControl, cleanupErr)
	}
	return result, code, prior
}
