package stream

import (
	"strings"

	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clwire "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/wire"
	clquota "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/internal/quota"
	authdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/authentication"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskquota "github.com/hishamkaram/delegation-layer/internal/task/quota"
)

const claudeTerminalAPIError = "api_error"

// classifiesFailedRequests reports whether the immutable policy classifies a
// documented failed final request as a provider failure.
func (a *completionAttribution) classifiesFailedRequests() bool {
	return a != nil && a.failedRequests
}

// observeRateLimit records whether the latest same-session rate-limit event
// states a structured rejection. Only the follow-up policy reads it. The
// rate_limit_info object is projected separately from the event wire, so an
// absent, null, mistyped, ambiguous, or unknown value clears the pending
// rejection and never changes the stream verdict. No provider value is kept.
func (a *completionAttribution) observeRateLimit(state *eventState, event clwire.Event) {
	if a == nil || !a.failedRequests {
		return
	}
	a.quotaPending = nil
	a.quotaRejected = state.initSeen && claudeEventSessionIs(event, state.init.sessionID) && clquota.Rejected(event.Value)
	if a.quotaRejected {
		a.quotaPending = clquota.ResetAdvice(event.Value)
	}
}

// consumeQuota attributes the pending rejection to one root result and resets
// it, so a rejection settled by an earlier result never describes a later one.
func (a *completionAttribution) consumeQuota(completion claudeResultCompletion) bool {
	if a == nil || !a.failedRequests {
		return false
	}
	correlated := a.quotaRejected && completion.terminalReason == claudeTerminalAPIError
	a.quotaRejected = false
	a.quotaConsumed = nil
	if correlated {
		a.quotaConsumed = a.quotaPending
	}
	a.quotaPending = nil
	return correlated
}

// quotaFault reports whether the result whose fault the predicate reports was
// correlated with an exhausted quota, using the precedence of
// refusalForProvider and unsupportedCompletionField.
func (a *completionAttribution) quotaFault(state eventState) bool {
	if a == nil || !a.failedRequests {
		return false
	}
	if state.resultSeen {
		if fault := a.resultFault(state.result); fault.refusal != "" {
			return a.principalQuota
		}
	}
	return a.completionFault().quota
}

func claudeEventSessionIs(event clwire.Event, sessionID string) bool {
	value, ok := event.Fields["session_id"]
	if !ok {
		return false
	}
	observed, err := value.String(128)
	return err == nil && observed == sessionID
}

// claudeQuotaExhausted reports whether a provider-failed refusal is the root
// api_error result that the follow-up policy correlated with the latest
// same-session structured rate-limit rejection. A start or capture fault, a
// malformed stream, or an identity mismatch never reports a quota.
func claudeQuotaExhausted(input predicate.Input, state eventState, refusal, providerID string) bool {
	if !strings.HasPrefix(refusal, refusalProviderFailed) || input.Seal.InvocationState == exitrecord.InvocationStartFailed || input.Seal.Error != "" ||
		state.semanticFault() || !state.initSeen || !identityMatchesProvider(input, state.init.sessionID, providerID) {
		return false
	}
	return state.attribution.quotaFault(state)
}

// claudeRejectionDiagnostic is the sanitized diagnostic of a rejected current
// stream: the constant quota diagnostic when the follow-up policy correlated
// the reported failure with an exhausted quota, and the refusal's otherwise.
// A fault of Delegate's own interaction record never blames Claude.
func claudeRejectionDiagnostic(input predicate.Input, state eventState, refusal, providerID string) outputdiagnostic.OutputDiagnostic {
	if diagnostic, ours := exectransport.RecordFaultDiagnostic(input.Seal.Error); ours {
		return diagnostic
	}
	if claudeQuotaExhausted(input, state, refusal, providerID) {
		return clquota.Diagnostic()
	}
	if claudeAuthenticationFailed(input, state, refusal, providerID) {
		return authdiagnostic.ProviderAuthenticationFailureDiagnostic()
	}
	return claudeRefusalDiagnostic(refusal, state)
}

func claudeQuotaAdvice(input predicate.Input, state eventState, refusal, providerID string) *taskquota.QuotaAdvice {
	if providerID != clcontract.Provider || !claudeQuotaExhausted(input, state, refusal, providerID) || state.attribution == nil {
		return nil
	}
	a := state.attribution
	if state.resultSeen && a.resultFault(state.result).refusal != "" {
		return taskquota.CloneQuotaAdvice(a.principalFault.quotaAdvice)
	}
	return taskquota.CloneQuotaAdvice(a.completionFault().quotaAdvice)
}
