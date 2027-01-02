package supervisorupgrade

import (
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/controlfact"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/entryrefusal"
)

// The owner validates this diagnostic DTO before it reaches the public error.
// Its safe metadata never reconstructs the owner's private error graph.
func FactCause(fact infraupgrade.UpgradeFailureFact, cause error) error {
	if fact == (infraupgrade.UpgradeFailureFact{}) {
		return cause
	}
	if entryrefusal.IsReason(fact.ReasonCode) {
		return prooferr.Classify(entryrefusal.Reported(fact.ResourceID, fact.Name, fact.ReasonCode), cause)
	}
	return prooferr.Classify(&controlfact.ControlFactError{ResourceKind: fact.ResourceKind, ResourceID: fact.ResourceID, FactKind: fact.FactKind, Name: fact.Name, ReasonCode: fact.ReasonCode, NextAction: fact.NextAction, Cause: task.ErrEvidenceFault}, cause)
}
