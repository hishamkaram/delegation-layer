package upgrade

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
)

// FailureFact projects the named fact in cause. A fact outside the kinds that
// the upgrade report can carry, such as a state root refusal, stays with its
// owner: an invalid fact would make the whole report unreadable. So does a fact
// that holds only alone when another fault stands beside it.
func FailureFact(cause error) UpgradeFailureFact {
	var fact *controlfact.ControlFactError
	if !errors.As(cause, &fact) || fact == nil || !fact.HoldsFor(cause) {
		return UpgradeFailureFact{}
	}
	projected := UpgradeFailureFact{ResourceKind: fact.ResourceKind, ResourceID: fact.ResourceID, FactKind: fact.FactKind, Name: fact.Name, ReasonCode: fact.ReasonCode, NextAction: fact.NextAction}
	if projected.Validate() != nil {
		return UpgradeFailureFact{}
	}
	return projected
}
