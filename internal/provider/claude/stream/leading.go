package stream

import (
	clwire "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/wire"
	clresult "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/internal/result"
	taskquota "github.com/hishamkaram/delegation-layer/internal/task/quota"
)

// leadingStage is the boundary state of the scoped completion policy before
// the principal result. A resumed session can answer old background
// completions with empty zero-turn results that precede the caller's own
// result; the reducer accepts them only through this stage machine.
type leadingStage uint8

const (
	// leadingStart: no acknowledgement yet, and no root message since init.
	leadingStart leadingStage = iota
	// leadingAcknowledged: an acknowledgement was accepted since the last
	// boundary; one identical repeated init is permitted next.
	leadingAcknowledged
	// leadingReinitialized: that repeated init was consumed.
	leadingReinitialized
	// leadingRooted: a root message was seen since the last boundary, so no
	// acknowledgement or repeated init may follow.
	leadingRooted
)

// applyLeading decides one pre-principal record under the scoped policy and
// reports whether it fully handled the record. Every other record continues
// through the shared current-event rules. Frozen policies never route here.
func (a *completionAttribution) applyLeading(state *eventState, event clwire.Event) bool {
	if a == nil || !a.scoped || state.semanticErr != nil {
		return false
	}
	switch event.TypeName {
	case "result":
		return a.routeLeadingResult(state, event)
	case "assistant", "user":
		if event.Scope == clwire.Root {
			a.stage = leadingRooted
		}
	case "system":
		if state.initSeen && clwire.IsInit(event) {
			a.acceptLeadingInit(state, event)
			return true
		}
	}
	return false
}

// routeLeadingResult claims a result whose origin is a task notification; a
// result of any other origin is the caller's candidate principal.
func (a *completionAttribution) routeLeadingResult(state *eventState, event clwire.Event) bool {
	completion, err := decodeClaudeResultCompletion(event.Value, a.advisoryWire())
	if err != nil || !completion.origin.present || completion.origin.kind != claudeOriginTaskNotification {
		return false
	}
	if bindClaudeCurrentSession(state, event) {
		a.acceptLeadingAcknowledgement(state, event, completion)
	}
	return true
}

func (a *completionAttribution) acceptLeadingAcknowledgement(state *eventState, event clwire.Event, completion claudeResultCompletion) {
	switch {
	case !state.initSeen:
		state.markSemantic("result precedes system/init")
	case a.stage == leadingRooted:
		state.markSemantic("leading acknowledgement follows a root message")
	case completion.origin.subkindPresent:
		state.markSemantic("leading acknowledgement has an origin subkind")
	case completion.index == nil || *completion.index != a.nextIndex:
		state.markSemantic("leading acknowledgement result_index is not consecutive from 0")
	default:
		a.recordLeadingAcknowledgement(state, event, completion)
	}
}

// recordLeadingAcknowledgement validates one acknowledgement's shape. A failed
// or refused one is retained through the follow-up refusal channel; a
// successful one must be exactly the documented empty zero-turn result. It
// never writes the principal result, answer, usage, or cost baseline.
func (a *completionAttribution) recordLeadingAcknowledgement(state *eventState, event clwire.Event, completion claudeResultCompletion) {
	a.consumeAuthentication(completion)
	quota := a.consumeQuota(completion)
	result, err := clresult.Current(event.Fields, state.init.sessionID, event.Value, a.classifiesFailedRequests())
	if err != nil {
		state.markSemantic(err.Error())
		return
	}
	fault := a.statedFault(result, completion)
	fault.authentication = a.authConsumed
	fault.quota = quota
	fault.quotaAdvice = taskquota.CloneQuotaAdvice(a.quotaConsumed)
	switch fault.refusal {
	case "":
		state.markSemantic("leading acknowledgement carries an answer")
		return
	case refusalEmpty:
		if !isEmptyZeroTurnResult(result, completion) {
			state.markSemantic("leading acknowledgement is not an empty zero-turn result")
			return
		}
	default:
		a.recordFollowUpFault(fault)
	}
	a.indexed = true
	a.nextIndex++
	a.stage = leadingAcknowledged
}

func isEmptyZeroTurnResult(result clresult.Record, completion claudeResultCompletion) bool {
	return result.AnswerSeen && result.CurrentAnswerSet && result.CurrentAnswer.Len() == 0 && !result.CurrentAnswer.HasNUL() && completion.zeroTurns
}

// acceptLeadingInit admits one identical repeated init after an
// acknowledgement and before any root message.
func (a *completionAttribution) acceptLeadingInit(state *eventState, event clwire.Event) {
	if !bindClaudeCurrentSession(state, event) {
		return
	}
	if a.stage != leadingAcknowledged {
		state.markSemantic("system/init repeats outside a leading acknowledgement boundary")
		return
	}
	if a.requireSameInit(state, event.Fields, "leading system/init changed the native identity") {
		a.stage = leadingReinitialized
	}
}
