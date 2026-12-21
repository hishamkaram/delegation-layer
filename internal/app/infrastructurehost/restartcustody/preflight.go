package restartcustody

import (
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"

	"github.com/hishamkaram/delegation-layer/internal/pueue/restartstate"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/waitcustody"
)

// Require turns one preflight observation into the fresh
// restart decision. Only a clean unavailable observation of the exact startup
// is the typed refusal; an invalid or foreign observation is a fault.
func Require(observed infrarestart.RuntimeRestartPreflight, from infrarestart.RuntimeRestartReference) error {
	if err := observed.Validate(); err != nil {
		return err
	}
	if observed.From != from {
		return infraorigin.ErrIdentity
	}
	if observed.Custody == infrarestart.RuntimeRestartCustodyUnavailable {
		return &restartstate.PrivateRuntimeRestartError{ReasonCode: string(infrapreparation.PreparationReasonRuntimeRestartCustodyUnavailable), Err: waitcustody.ErrDaemonWaitCustody}
	}
	return nil
}
