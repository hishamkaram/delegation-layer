package session

import (
	"github.com/hishamkaram/delegation-layer/internal/config/policy"
	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/recordtext"
)

// SessionIdentity is an observed provider conversation, never a launch instruction.
type (
	SessionIdentity struct {
		Provider       string
		ConversationID string
	}
	SessionExpectation struct {
		Required bool
		ID       string
	}
)

func ValidateSessionIdentity(v SessionIdentity) error {
	if policy.ValidateProvider(v.Provider) != nil || !recordtext.Nonblank(v.ConversationID) {
		return recordfault.ErrIdentityMismatch
	}
	return nil
}
