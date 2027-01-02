package ownerframe

import (
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

// validateStarting accepts the answer only about another root and without a
// startup, because the start belongs to a different command. In every other
// respect the reply obeys the rules of a busy one.
func (r OwnerReply) validateStarting() error {
	if r.Action != OwnerEnsureOther || r.Startup != (infrastartup.StartupReference{}) {
		return infraorigin.ErrIdentity
	}
	r.Code = OwnerBusy
	return r.Validate()
}
