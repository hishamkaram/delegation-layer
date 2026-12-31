package stream

import (
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
)

// Interpreters constructs the complete set of fresh and replay-only interpreters.
func Interpreters() []predicate.Interpreter {
	return []predicate.Interpreter{
		NewInterpreter(clcontract.Mode), NewInterpreter(clcontract.WorkspaceWriteMode),
		newFollowUpInterpreter(clcontract.Mode), newFollowUpInterpreter(clcontract.WorkspaceWriteMode),
		newFollowUpInteractionInterpreter(clcontract.Mode), newFollowUpInteractionInterpreter(clcontract.WorkspaceWriteMode),
		newHistoricalNativeInterpreter(clcontract.Mode),
		newHistoricalNativeInterpreter(clcontract.WorkspaceWriteMode),
		newLegacyNativeInterpreter(),
		newLegacyNativeWorkspaceWriteInterpreter(),
		newLegacyPortableInterpreter(clcontract.Mode), newLegacyPortableInterpreter(clcontract.WorkspaceWriteMode),
		newLegacyInterpreter(),
		newInteractionInterpreter(clcontract.Mode),
		newInteractionInterpreter(clcontract.WorkspaceWriteMode),
		newAuthenticationInteractionInterpreter(clcontract.Mode), newAuthenticationInteractionInterpreter(clcontract.WorkspaceWriteMode),
		interactionInterpreter{mode: clcontract.Mode, historical: true},
		interactionInterpreter{mode: clcontract.WorkspaceWriteMode, historical: true},
		newPreviousNativeProbeInterpreter(clcontract.Mode),
		newPreviousNativeProbeInterpreter(clcontract.WorkspaceWriteMode),
		newPreviousInteractionInterpreter(clcontract.Mode),
		newPreviousInteractionInterpreter(clcontract.WorkspaceWriteMode),
		newPreAttributionInterpreter(clcontract.Mode),
		newPreAttributionInterpreter(clcontract.WorkspaceWriteMode),
		newPreAttributionInteractionInterpreter(clcontract.Mode),
		newPreAttributionInteractionInterpreter(clcontract.WorkspaceWriteMode),
		newUnscopedInterpreter(clcontract.WorkspaceWriteMode),
		newUnscopedInteractionInterpreter(clcontract.Mode),
		newUnscopedInteractionInterpreter(clcontract.WorkspaceWriteMode),
		newUnscopedInterpreter(clcontract.Mode),
		newScopedInterpreter(clcontract.Mode),
		newScopedInterpreter(clcontract.WorkspaceWriteMode),
		newScopedInteractionInterpreter(clcontract.Mode),
		newScopedInteractionInterpreter(clcontract.WorkspaceWriteMode),
		newAdvisoryInterpreter(clcontract.Mode), newAdvisoryInterpreter(clcontract.WorkspaceWriteMode),
		newAdvisoryInteractionInterpreter(clcontract.Mode), newAdvisoryInteractionInterpreter(clcontract.WorkspaceWriteMode),
		newProjectionInterpreter(clcontract.Mode), newProjectionInterpreter(clcontract.WorkspaceWriteMode),
	}
}
