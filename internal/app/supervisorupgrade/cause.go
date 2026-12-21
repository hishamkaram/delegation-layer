package supervisorupgrade

import (
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
)

// The owner validates this diagnostic DTO before it reaches the public error.
// Its safe metadata never reconstructs the owner's private error graph.
func FactCause(fact infraupgrade.UpgradeFailureFact, cause error) error {
	if fact == (infraupgrade.UpgradeFailureFact{}) {
		return cause
	}
	return prooferr.Classify(&controlfact.ControlFactError{ResourceKind: fact.ResourceKind, ResourceID: fact.ResourceID, FactKind: fact.FactKind, Name: fact.Name, ReasonCode: fact.ReasonCode, NextAction: fact.NextAction, Cause: task.ErrEvidenceFault}, cause)
}
