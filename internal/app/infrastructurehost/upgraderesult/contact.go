package upgraderesult

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/infrastructurehost/cleanupclaim"

	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Only an authenticated typed response and its identical pending marker may
// be normalized. Transport, cleanup, cancellation and independent faults retain
// their complete graph, even alongside a valid pending observation.
func NormalizeContact(outcome infraupgrade.UpgradeOutcome, cause error) (infraupgrade.UpgradeOutcome, error) {
	if cause == nil {
		return outcome, nil
	}
	marker := infraprotocol.ErrOwnerPending
	if outcome.Condition == infraupgrade.UpgradeBusy {
		marker = infraprotocol.ErrOwnerBusy
	}
	if (outcome.Condition == infraupgrade.UpgradePending || outcome.Condition == infraupgrade.UpgradeBusy) && !cleanupclaim.Retained(cause) && !taskdir.CleanupFault(cause) && prooferr.AllErrorCauses(cause, func(err error) bool { return errors.Is(err, marker) }) {
		return outcome, nil
	}
	return outcome, cause
}
