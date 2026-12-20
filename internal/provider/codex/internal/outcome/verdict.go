package outcome

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
)

func SealRefusal(seal exitrecord.ProviderExitRecord) string {
	if seal.InvocationState == exitrecord.InvocationStartFailed {
		return ProviderFailed + ": start_failed: " + seal.Error
	}
	if seal.Error != "" {
		return ProviderFailed + ": seal_error: " + seal.Error
	}
	if seal.ExitCode != 0 {
		return fmt.Sprintf("%s: exit_code=%d", ProviderFailed, seal.ExitCode)
	}
	return ""
}

func IdentityMatches(input predicate.Input, threadID string) bool {
	return IdentityMatchesForProvider(input, threadID, cxcontract.Provider)
}

func IdentityMatchesForProvider(input predicate.Input, threadID, provider string) bool {
	if !cxcontract.ValidThreadID(threadID) {
		return false
	}
	if input.ExpectedSession.Required {
		if !cxcontract.ValidThreadID(input.ExpectedSession.ID) || input.ExpectedSession.ID != threadID {
			return false
		}
	} else if input.ExpectedSession.ID != "" {
		return false
	}
	if input.RecordedSession != nil && (input.RecordedSession.Provider != provider || input.RecordedSession.ConversationID != threadID) {
		return false
	}
	return true
}
