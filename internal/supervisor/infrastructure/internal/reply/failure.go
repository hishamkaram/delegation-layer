package reply

import (
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startcontention"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// QuietFailureCode selects failures that leave the resident serving: pending
// or busy work, another root that a different command is still starting, and a
// restart custody refusal before any acceptance, which changed nothing. Every
// other failure is a resident connection fault.
func QuietFailureCode(reply ownerframe.OwnerReply, err error, failure infrapreparation.PreparationFailure) (ownerframe.OwnerReplyCode, bool) {
	manual := reply.Report == (infrapreparation.ManualMigrationReport{})
	accepted := reply.RuntimeRestart != (infrarestart.RuntimeRestartReport{})
	switch {
	case manual && failure.RuntimeRestartPending():
		return busyOrPending(reply.Startup != (infrastartup.StartupReference{})), true
	case manual && !accepted && failure.RuntimeRestartCustodyRefused():
		return ownerframe.OwnerRefused, true
	case reply.Action == ownerframe.OwnerEnsureOther && startcontention.Only(err):
		return ownerframe.OwnerStarting, true
	case failure.RuntimeQuiescenceBusy():
		return busyOrPending(accepted), true
	case manual && prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, task.ErrLockBusy) || errors.Is(cause, infraprotocol.ErrOwnerBusy)
	}):
		return busyOrPending(accepted), true
	}
	return ownerframe.OwnerFault, false
}

func busyOrPending(pending bool) ownerframe.OwnerReplyCode {
	if pending {
		return ownerframe.OwnerPending
	}
	return ownerframe.OwnerBusy
}
