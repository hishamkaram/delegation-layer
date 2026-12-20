package upgrade

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
)

func FailureFact(cause error) UpgradeFailureFact {
	var fact *controlfact.ControlFactError
	if !errors.As(cause, &fact) || fact == nil {
		return UpgradeFailureFact{}
	}
	return UpgradeFailureFact{ResourceKind: fact.ResourceKind, ResourceID: fact.ResourceID, FactKind: fact.FactKind, Name: fact.Name, ReasonCode: fact.ReasonCode, NextAction: fact.NextAction}
}
