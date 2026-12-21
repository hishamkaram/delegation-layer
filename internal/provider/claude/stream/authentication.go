package stream

import (
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clwire "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/wire"
	clpolicyversion "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/policy"
	"github.com/hishamkaram/delegation-layer/internal/provider/claude/streamfield"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
)

func newFollowUpInterpreter(mode string) predicate.Interpreter {
	ref := clcontract.FollowUpReference(mode)
	return interpreter{mode: mode, streamReference: &ref, completion: clpolicyversion.FollowUp}
}

func newFollowUpInteractionInterpreter(mode string) predicate.Interpreter {
	ref := clcontract.FollowUpInteractionReference(mode)
	return interactionInterpreter{mode: mode, reference: &ref, completion: clpolicyversion.FollowUp}
}

// The immutable reducer owns this correlation. It stores booleans only; raw
// authentication text is never retained or inspected.
func (a *completionAttribution) observeAuthentication(state *eventState, event clwire.Event) {
	if a == nil || !a.authentication || event.TypeName != "assistant" || event.Scope != clwire.Root {
		return
	}
	a.authPending = false
	if !state.initSeen || !claudeEventSessionIs(event, state.init.sessionID) {
		return
	}
	fields, err := event.Value.Object("error")
	if err != nil {
		return
	}
	code, present, err := streamfield.OptionalString(fields, "error", 64)
	a.authPending = err == nil && present && code == "authentication_failed"
}

func (a *completionAttribution) consumeAuthentication(completion claudeResultCompletion) {
	a.authConsumed = a.authentication && a.authPending && completion.terminalReason == claudeTerminalAPIError
	a.authPending = false
}

func claudeAuthenticationFailed(input predicate.Input, state eventState, refusal, providerID string) bool {
	if providerID != clcontract.Provider || !strings.HasPrefix(refusal, refusalProviderFailed) || input.Seal.InvocationState == exitrecord.InvocationStartFailed || input.Seal.Error != "" || state.semanticFault() || !state.initSeen || !identityMatchesProvider(input, state.init.sessionID, providerID) || state.attribution == nil || !state.attribution.authentication {
		return false
	}
	a := state.attribution
	if state.resultSeen && a.resultFault(state.result).refusal != "" {
		return a.principalAuth
	}
	return a.completionFault().authentication
}
