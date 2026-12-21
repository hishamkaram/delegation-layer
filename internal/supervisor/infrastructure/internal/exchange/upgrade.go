package exchange

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
)

// CompleteUpgrade keeps cleanup independent of the exchange failure and
// discards owner data unless the complete subject and records were verified.
func CompleteUpgrade(reply ownerframe.OwnerUpgradeReply, phase infraupgrade.UpgradeClientPhase, step infraupgrade.UpgradeClientStep, attempted, verified bool, exchangeErr, cleanupErr error) (ownerframe.OwnerUpgradeReply, error) {
	unknown := phase == infraupgrade.UpgradeClientMutation && attempted && !verified
	cause := errors.Join(infraupgrade.WrapUpgradeClientFailure(phase, step, unknown, exchangeErr), infraupgrade.WrapUpgradeClientFailure(phase, infraupgrade.UpgradeClientCleanup, unknown, cleanupErr))
	if cause == nil {
		return reply, nil
	}
	if !verified {
		reply = ownerframe.OwnerUpgradeReply{}
	}
	return reply, Redact(cause)
}
