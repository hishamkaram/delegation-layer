package exitcode

import (
	"github.com/hishamkaram/delegation-layer/internal/config"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
)

func Classify(err error, fallback int) int {
	if err == nil {
		return 0
	}
	for _, candidate := range []error{config.ErrInvalidBudget, config.ErrInvalidMode, config.ErrUnsupportedProvider, config.ErrInvalidCwd, config.ErrRootWorkspaceOverlap, config.ErrTokenBudgetRejected, config.ErrRawArgvRejected, config.ErrBriefNotFound, config.ErrBriefNotRegular, config.ErrBriefTooLarge, recordid.ErrInvalidTaskID, recordid.ErrInvalidRootID, task.ErrRequestConflict, taskfault.ErrIdentityMismatch, task.ErrInvalidPermit, task.ErrIncompatiblePredicate, queueprotocol.ErrConfiguration} {
		// A refusal joined to a failed proof is not established.
		if prooferr.DecisionIs(err, candidate) {
			return 2
		}
	}
	if startcontention.Only(err) {
		return 1
	}
	if prooferr.DecisionIs(err, queueprotocol.ErrBinding) || prooferr.DecisionIs(err, inspectioncontract.ErrAdmissionExpired) {
		return 1
	}
	if prooferr.DecisionIs(err, providercontract.ErrProfileUnavailable) {
		return 2
	}
	return fallback
}
