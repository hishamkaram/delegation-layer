package interpretationbinding

import (
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

func Validate(input predicate.Input, result taskinterpretation.Interpretation) error {
	if result.Session == nil {
		return nil
	}
	session := result.Session
	if session.Provider != input.Seal.Predicate.Adapter {
		return taskfault.ErrIdentityMismatch
	}
	if input.ExpectedSession.Required && session.ConversationID != input.ExpectedSession.ID {
		return taskfault.ErrIdentityMismatch
	}
	if input.RecordedSession != nil && *session != *input.RecordedSession {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}
