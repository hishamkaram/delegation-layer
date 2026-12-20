package exchange

import (
	"context"
	"errors"

	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
)

func UpgradeCause(condition infraupgrade.UpgradeCondition) error {
	switch condition {
	case infraupgrade.UpgradeOK:
		return nil
	case infraupgrade.UpgradePending:
		return infraprotocol.ErrOwnerPending
	case infraupgrade.UpgradeBusy:
		return infraprotocol.ErrOwnerBusy
	case infraupgrade.UpgradeUnsupported:
		return infraprotocol.ErrOwnerIncompatible
	case infraupgrade.UpgradeTimeout:
		return errors.Join(infraprotocol.ErrOwnerRequest, context.DeadlineExceeded)
	case infraupgrade.UpgradeRefused, infraupgrade.UpgradeFault:
		return infraprotocol.ErrOwnerRequest
	}
	return infraorigin.ErrIdentity
}
