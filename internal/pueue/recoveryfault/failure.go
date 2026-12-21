package recoveryfault

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// PrivateRecoveryError retains the cause while giving callers a bounded,
// path-free explanation of a private-supervisor recovery decision.
type PrivateRecoveryError struct {
	ReasonCode string
	Err        error
}

func (e *PrivateRecoveryError) Error() string { return e.Err.Error() }

func (e *PrivateRecoveryError) Unwrap() error { return e.Err }

// Migration reports a recovery refusal that requires migration,
// classified by the shared owner. Only a classified refusal carries a reason.
func Migration(reason string, err error) error {
	classified := prooferr.Classify(protocol.ErrPrivateSupervisorMigrationRequired, err)
	if !prooferr.DecisionIs(classified, protocol.ErrPrivateSupervisorMigrationRequired) {
		return classified
	}
	return &PrivateRecoveryError{ReasonCode: reason, Err: classified}
}
