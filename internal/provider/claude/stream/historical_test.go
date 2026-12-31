package stream

import (
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clregistryfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/registryfixture"
	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
	clstreamfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/streamfixture"
	clpolicyversion "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/policy"
	"github.com/hishamkaram/delegation-layer/internal/task"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

const (
	scopeOddParentTypeField    = `,"parent_tool_use_id":7`
	scopeOddParentAliasedField = `,"Parent_Tool_Use_Id":"toolu_scope_agent"`
)

func followUpTraceForMode(mode string) []string {
	lines := clstreamfixture.NativeFollowUpTrace()
	for index, line := range lines {
		if line == clstreamfixture.WriteInitLine(clsessionfixture.UUID) {
			lines[index] = interactiveInitLine(mode)
		}
	}
	return lines
}

func TestUnscopedRevisionKeepsUnscopedInterpretation(t *testing.T) {
	registry := clregistryfixture.New(t, Interpreters())
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		frozen, err := registry.Resolve(clcontract.UnscopedReference(mode))
		if err != nil {
			t.Fatal(err)
		}
		current := NewInterpreter(mode)
		nested := childScopeCases(mode, false)[0].lines
		if rejected, answer := evaluateWriteTrace(t, frozen, nested); rejected.Verdict != task.VerdictRejected || rejected.Refusal != refusalMalformed || answer != "" {
			t.Fatalf("%s unscoped revision accepted nested messages before a parent init: %+v answer=%q", mode, rejected, answer)
		}
		// The current revision frames every accepted root answer; nested
		// assistant text is never a section.
		if committed, answer := evaluateWriteTrace(t, current, nested); committed.Verdict != task.VerdictCommitted || answer != expectedResponses(t, nested) {
			t.Fatalf("%s current revision rejected nested messages: %+v answer=%q", mode, committed, answer)
		}
		// The unscoped revision never read the field: any value is an ordinary
		// root message, and the retained decoder label must not reject globally.
		initial, principal := interactiveInitLine(mode), clstreamfixture.AttributedResultLine(clstreamfixture.TracePrincipalText, `,"result_index":0`, 4, "0.1")
		followUp := clstreamfixture.AttributedResultLine("neutral", clstreamfixture.NotificationAttribution(1), 1, "0.2")
		for _, field := range []string{scopeOddParentTypeField, scopeOddParentAliasedField, `,"parent_tool_use_id":""`} {
			odd := []string{initial, principal, initial, scopeMessage("assistant", field, scopeTextBlock), followUp}
			if retained, answer := evaluateWriteTrace(t, frozen, odd); retained.Verdict != task.VerdictCommitted || answer != clstreamfixture.TracePrincipalText {
				t.Fatalf("%s unscoped revision rejected %s: %+v answer=%q", mode, field, retained, answer)
			}
			if scoped, _ := evaluateWriteTrace(t, current, odd); scoped.Verdict != task.VerdictRejected {
				t.Fatalf("%s current revision accepted %s: %+v", mode, field, scoped)
			}
		}
	}
}

func TestUnscopedRevisionStillCommitsPayloadsWithoutNestedMessages(t *testing.T) {
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		frozen, err := clregistryfixture.New(t, Interpreters()).Resolve(clcontract.UnscopedReference(mode))
		if err != nil {
			t.Fatal(err)
		}
		for name, lines := range map[string][]string{
			"native follow-up trace": followUpTraceForMode(mode),
			"human indexed single":   {interactiveInitLine(mode), clstreamfixture.AttributedResultLine(clstreamfixture.TracePrincipalText, `,"result_index":0,"origin":{"kind":"human"}`, 1, "0.1")},
			"legacy single":          {interactiveInitLine(mode), resultLine(clsessionfixture.UUID, clstreamfixture.TracePrincipalText)},
		} {
			retained, retainedAnswer := evaluateWriteTrace(t, frozen, lines)
			scoped, scopedAnswer := evaluateWriteTrace(t, NewInterpreter(mode), lines)
			// The retained revision stays principal-only; the current revision
			// frames every accepted root answer and keeps principal accounting.
			if retained.Verdict != task.VerdictCommitted || retainedAnswer != clstreamfixture.TracePrincipalText || scoped.Verdict != task.VerdictCommitted ||
				scopedAnswer != expectedResponses(t, lines) || !reflect.DeepEqual(retained.Usage, scoped.Usage) {
				t.Fatalf("%s %s retained=%+v/%q current=%+v/%q", mode, name, retained, retainedAnswer, scoped, scopedAnswer)
			}
		}
	}
}

func TestUnscopedInteractionRevisionKeepsUnscopedInterpretation(t *testing.T) {
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		t.Run(mode+"/nested messages", func(t *testing.T) { requireInteractiveNestedMessageScope(t, mode) })
		t.Run(mode+"/ignored parent field", func(t *testing.T) { requireInteractiveIgnoredParentField(t, mode) })
		t.Run(mode+"/end of stream", func(t *testing.T) { requireInteractiveReopenedSettlement(t, mode) })
	}
}

func wrapInteractiveSession(lines []string) []string {
	return append(append([]string{interactiveRunning}, lines...), interactiveIdle)
}

// requireInteractiveNestedMessageScope requires interactive-v4 to reject a
// nested message before a parent init, as before message scope existed, while
// it keeps committing its native follow-up trace and interactive-v5 accepts
// the nested message.
func requireInteractiveNestedMessageScope(t *testing.T, mode string) {
	t.Helper()
	frozen, current := newUnscopedInteractionInterpreter(mode), newInteractionInterpreter(mode)
	nested := wrapInteractiveSession(childScopeCases(mode, false)[0].lines)
	if rejected, answer := evaluateInteractiveTrace(t, frozen, nested); rejected.Verdict != task.VerdictRejected || answer != "" {
		t.Fatalf("%s interactive-v4 accepted nested messages before a parent init: %+v answer=%q", mode, rejected, answer)
	}
	if committed, answer := evaluateInteractiveTrace(t, current, nested); committed.Verdict != task.VerdictCommitted || answer != expectedResponses(t, nested) {
		t.Fatalf("%s current interactive revision rejected nested messages: %+v answer=%q", mode, committed, answer)
	}
	if committed, answer := evaluateInteractiveTrace(t, frozen, interactiveFollowUpTrace(mode)); committed.Verdict != task.VerdictCommitted || answer != clstreamfixture.TracePrincipalText {
		t.Fatalf("%s interactive-v4 no longer commits its native follow-up trace: %+v answer=%q", mode, committed, answer)
	}
}

// requireInteractiveIgnoredParentField requires interactive-v4 never to read
// parent_tool_use_id: an odd value is an ordinary root message.
func requireInteractiveIgnoredParentField(t *testing.T, mode string) {
	t.Helper()
	initial, principal := interactiveInitLine(mode), clstreamfixture.AttributedResultLine(clstreamfixture.TracePrincipalText, `,"result_index":0`, 4, "0.1")
	odd := wrapInteractiveSession([]string{initial, principal, initial, scopeMessage("assistant", scopeOddParentTypeField, scopeTextBlock), clstreamfixture.AttributedResultLine("neutral", clstreamfixture.NotificationAttribution(1), 1, "0.2")})
	if retained, answer := evaluateInteractiveTrace(t, newUnscopedInteractionInterpreter(mode), odd); retained.Verdict != task.VerdictCommitted || answer != clstreamfixture.TracePrincipalText {
		t.Fatalf("%s interactive-v4 rejected an ignored parent field: %+v answer=%q", mode, retained, answer)
	}
}

// requireInteractiveReopenedSettlement pins the end-of-stream columns of each
// attributed interactive revision. Interactive-v4 never re-checked the session
// at end of stream, so every reopened case commits the principal answer;
// interactive-v5 commits only the cases that are settled.
func requireInteractiveReopenedSettlement(t *testing.T, mode string) {
	t.Helper()
	frozen, current := newUnscopedInteractionInterpreter(mode), newInteractionInterpreter(mode)
	for _, tc := range reopenedSettlementCases(mode) {
		lines := append(closedInteractiveTrace(mode), tc.tail...)
		interpretation, answer := evaluateInteractiveTrace(t, frozen, lines)
		if interpretation.Verdict != task.VerdictCommitted || answer != clstreamfixture.TracePrincipalText {
			t.Fatalf("%s interactive-v4 end-of-stream %q: %+v answer=%q", mode, tc.name, interpretation, answer)
		}
		strict, strictAnswer := evaluateInteractiveTrace(t, current, lines)
		if (strict.Verdict == task.VerdictCommitted) != tc.settled || (tc.settled && strictAnswer != expectedResponses(t, lines)) {
			t.Fatalf("%s current interactive end-of-stream %q: %+v answer=%q", mode, tc.name, strict, strictAnswer)
		}
	}
}

// TestFrozenInteractiveV3SystemOnlyPostClosureInterpretationUnchanged pins the
// released single-result replay: it has no end-of-stream settlement check, so a
// closed invocation followed only by system events keeps its recorded verdict.
// The frozen attributed interactive-v4 keeps the same end-of-stream rule; only
// the scoped interactive-v5 requires the current idle settlement.
func TestFrozenInteractiveV3SystemOnlyPostClosureInterpretationUnchanged(t *testing.T) {
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		frozen := newPreAttributionInteractionInterpreter(mode)
		tests := []struct {
			name       string
			tail       []string
			frozenWant string
			unscoped   string
			scoped     string
		}{
			{"session running at EOF", []string{interactiveRunning}, task.VerdictCommitted, task.VerdictCommitted, task.VerdictRejected},
			{"session requires action at EOF", []string{interactiveRequiresAction}, task.VerdictCommitted, task.VerdictCommitted, task.VerdictRejected},
			{"session idle again", []string{interactiveRunning, interactiveIdle}, task.VerdictCommitted, task.VerdictCommitted, task.VerdictCommitted},
			{"repeated init after closure", []string{interactiveInitLine(mode)}, task.VerdictRejected, task.VerdictRejected, task.VerdictRejected},
		}
		for _, tc := range tests {
			lines := append(closedInteractiveTrace(mode), tc.tail...)
			if got, answer := evaluateInteractiveTrace(t, frozen, lines); got.Verdict != tc.frozenWant || (got.Verdict == task.VerdictCommitted && answer != clstreamfixture.TracePrincipalText) {
				t.Fatalf("%s interactive-v3 %q changed: %+v answer=%q", mode, tc.name, got, answer)
			}
			attributed := []struct {
				interpreter predicate.Interpreter
				want        string
			}{{newUnscopedInteractionInterpreter(mode), tc.unscoped}, {newInteractionInterpreter(mode), tc.scoped}}
			for _, revision := range attributed {
				if got, _ := evaluateInteractiveTrace(t, revision.interpreter, lines); got.Verdict != revision.want {
					t.Fatalf("%s %s %q verdict=%s want %s", mode, revision.interpreter.Reference().Version, tc.name, got.Verdict, revision.want)
				}
			}
		}
	}
}

// TestFrozenLiveInteractionKeepsUnscopedToolResultResolution pins the retained
// live behavior that only the scoped revision changes: a nested agent's
// tool_result carrying a colliding tool_use_id resolves the root question.
func TestFrozenLiveInteractionKeepsUnscopedToolResultResolution(t *testing.T) {
	const question = `{"type":"control_request","request_id":"native-question","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","tool_use_id":"toolu_question","input":{"questions":[{"question":"Choose","options":[{"label":"Blue"}]}]}}}`
	request := taskspec.TaskRecord{RootID: clsessionfixture.RootID, TaskID: clsessionfixture.TaskID, Mode: clcontract.Mode}
	protocol, err := newClaudeInteractionWithCapture(clcontract.Provider, request, tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}, nil, true, clpolicyversion.Unscoped)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := protocol.(*claudeInteraction)
	if !ok {
		t.Fatal("wrong protocol")
	}
	receiveClaudeRecord(t, p, interactiveInitLine(clcontract.Mode))
	receiveClaudeRecord(t, p, question)
	nested := scopeMessage("user", scopeChildParent, `{"type":"tool_result","tool_use_id":"toolu_question","content":"answered"}`)
	if update := receiveClaudeRecord(t, p, nested); len(update.Events) != 1 || update.Events[0].Kind != "resolved" || len(p.pending) != 0 {
		t.Fatalf("retained unscoped resolution changed: %+v pending=%d", update.Events, len(p.pending))
	}
}
