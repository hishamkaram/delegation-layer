package reply

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// FailureCode classifies faults after the server has retained its diagnostic.
func FailureCode(reply ownerframe.OwnerReply, err error) ownerframe.OwnerReplyCode {
	switch {
	case reply.Report == (infrapreparation.ManualMigrationReport{}) && reply.RuntimeRestart == (infrarestart.RuntimeRestartReport{}) && prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, infraprotocol.ErrOwnerIncompatible)
	}):
		return ownerframe.OwnerIncompatible
	case errors.Is(err, context.DeadlineExceeded):
		return ownerframe.OwnerTimeout
	}
	return ownerframe.OwnerFault
}
