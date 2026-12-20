package stream

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clevidence "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/evidencefixture"
	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
	clstreamfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/streamfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

func evaluateWriteTrace(t *testing.T, v predicate.Interpreter, lines []string) (taskinterpretation.Interpretation, string) {
	t.Helper()
	stdout := clstreamfixture.JSONL(lines...)
	input := predicate.Input{Seal: clevidence.Seal(stdout, v.Reference()), ExpectedSession: tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}}
	var answer bytes.Buffer
	interpretation, err := v.Evaluate(input, &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil {
		t.Fatalf("evaluate: %v", err)
	}
	return interpretation, answer.String()
}

func TestAttributedCompletionPublishesPrincipalAnswerFromNativeFollowUpTrace(t *testing.T) {
	interpretation, answer := evaluateWriteTrace(t, NewWorkspaceWriteInterpreter(), clstreamfixture.NativeFollowUpTrace())
	if interpretation.Verdict != task.VerdictCommitted || answer != expectedResponses(t, clstreamfixture.NativeFollowUpTrace()) || len(interpretation.Diagnostics) != 0 {
		t.Fatalf("interpretation=%+v answer=%q", interpretation, answer)
	}
	if interpretation.Session == nil || *interpretation.Session != (tasksession.SessionIdentity{Provider: clcontract.Provider, ConversationID: clsessionfixture.UUID}) {
		t.Fatalf("session=%+v", interpretation.Session)
	}
	if err := taskinterpretation.ValidateInterpretation(interpretation); err != nil {
		t.Fatal(err)
	}
	if len(interpretation.Usage) != 2 {
		t.Fatalf("usage=%+v", interpretation.Usage)
	}
	main, whole := interpretation.Usage[0], interpretation.Usage[1]
	assertClaudeInt64(t, "principal num_turns", main.NumTurns, 12)
	if main.Scope != taskusage.UsageScopeMainAgent || main.Reliability != taskusage.UsageReliabilityReported {
		t.Fatalf("main usage=%+v", main)
	}
	if whole.Scope != taskusage.UsageScopeWholeTree || whole.EstimatedCostUSD == nil || *whole.EstimatedCostUSD != "0.5157" {
		t.Fatalf("cumulative cost must come from the settled result without summing: %+v", whole)
	}
}

func TestPreAttributionRevisionStillRejectsNativeFollowUpTrace(t *testing.T) {
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		lines := clstreamfixture.NativeFollowUpTrace()
		if mode == clcontract.Mode {
			for _, index := range []int{3, clstreamfixture.TraceFirstInit, clstreamfixture.TraceSecondInit} {
				lines[index] = clstreamfixture.InitLine(clsessionfixture.UUID)
			}
		}
		interpretation, answer := evaluateWriteTrace(t, newPreAttributionInterpreter(mode), lines)
		if interpretation.Verdict != task.VerdictRejected || interpretation.Refusal != refusalMalformed || answer != "" {
			t.Fatalf("%s pre-attribution replay changed: %+v answer=%q", mode, interpretation, answer)
		}
		current, currentAnswer := evaluateWriteTrace(t, NewInterpreter(mode), lines)
		if current.Verdict != task.VerdictCommitted || currentAnswer != expectedResponses(t, lines) {
			t.Fatalf("%s attributed interpretation=%+v answer=%q", mode, current, currentAnswer)
		}
	}
}

func TestAttributedRecoveryReassessesPreAttributionSealWithoutRewriting(t *testing.T) {
	registry, err := predicate.New(Interpreters()...)
	if err != nil {
		t.Fatal(err)
	}
	source := clcontract.PreAttributionReferenceForMode(clcontract.WorkspaceWriteMode)
	recovery, err := registry.ResolveRecovery(source)
	if err != nil || !recovery.Target().Equal(clcontract.WorkspaceWriteReference()) {
		t.Fatalf("recovery=%v err=%v", recovery, err)
	}
	stdout := clstreamfixture.JSONL(clstreamfixture.NativeFollowUpTrace()...)
	original := bytes.Clone(stdout)
	input := predicate.Input{Seal: clevidence.Seal(stdout, source), ExpectedSession: tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}}
	var answer bytes.Buffer
	interpretation, err := recovery.Recover(input, &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || interpretation.Verdict != task.VerdictCommitted || answer.String() != expectedResponses(t, clstreamfixture.NativeFollowUpTrace()) {
		t.Fatalf("recovery interpretation=%+v answer=%q err=%v", interpretation, answer.String(), err)
	}
	if !input.Seal.Predicate.Equal(source) || !bytes.Equal(stdout, original) {
		t.Fatal("recovery rewrote the sealed source predicate or evidence")
	}
	previous, ok := newPreAttributionInterpreter(clcontract.WorkspaceWriteMode).(predicate.RecoveryInterpreter)
	if !ok {
		t.Fatal("pre-attribution interpreter does not expose the recovery contract")
	}
	if _, err := previous.Recover(input, &clevidence.Evidence{Stdout: stdout}, &answer); err == nil {
		t.Fatal("pre-attribution revision became a recovery target")
	}
}

func TestAttributedCompletionRejectsUnattributedOrUnsettledCycles(t *testing.T) {
	failedPrincipal := `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"` + clsessionfixture.UUID + `","errors":["failed"],"result_index":0}`
	tests := []struct {
		name   string
		mutate func([]string) []string
		want   string
	}{
		{"principal failed before notification success", clstreamfixture.WithTraceLine(clstreamfixture.TracePrincipal, failedPrincipal), refusalProviderFailed + ": error_during_execution: failed"},
		{"principal empty before notification answer", clstreamfixture.WithTraceLine(clstreamfixture.TracePrincipal, clstreamfixture.AttributedResultLine(" ", `,"result_index":0`, 12, "0.4747")), refusalEmpty},
		{"principal from notification", clstreamfixture.WithTraceLine(clstreamfixture.TracePrincipal, clstreamfixture.AttributedResultLine("x", clstreamfixture.NotificationAttribution(0), 1, "0.1")), refusalMalformed},
		{"principal from peer", clstreamfixture.WithTraceLine(clstreamfixture.TracePrincipal, clstreamfixture.AttributedResultLine("x", `,"result_index":0,"origin":{"kind":"peer"}`, 1, "0.1")), refusalMalformed},
		{"principal index gap", clstreamfixture.WithTraceLine(clstreamfixture.TracePrincipal, clstreamfixture.AttributedResultLine("x", `,"result_index":1`, 1, "0.1")), refusalMalformed},
		{"second root result without origin", clstreamfixture.WithTraceLine(clstreamfixture.TraceFirstFollowUp, clstreamfixture.AttributedResultLine("x", `,"result_index":1`, 1, "0.1")), refusalMalformed},
		{"follow-up human origin", clstreamfixture.WithTraceLine(clstreamfixture.TraceFirstFollowUp, clstreamfixture.AttributedResultLine("x", `,"result_index":1,"origin":{"kind":"human"}`, 1, "0.1")), refusalMalformed},
		{"scheduled trigger", clstreamfixture.WithTraceLine(clstreamfixture.TraceFirstFollowUp, clstreamfixture.AttributedResultLine("x", `,"result_index":1,"origin":{"kind":"task-notification","subkind":"scheduled-trigger"}`, 1, "0.1")), refusalMalformed},
		{"peer send message", clstreamfixture.WithTraceLine(clstreamfixture.TraceFirstFollowUp, clstreamfixture.AttributedResultLine("x", `,"result_index":1,"origin":{"kind":"task-notification","subkind":"peer-send-message"}`, 1, "0.1")), refusalMalformed},
		{"duplicate index", clstreamfixture.WithTraceLine(clstreamfixture.TraceSecondFollowUp, clstreamfixture.AttributedResultLine("x", clstreamfixture.NotificationAttribution(1), 1, "0.1")), refusalMalformed},
		{"index gap", clstreamfixture.WithTraceLine(clstreamfixture.TraceSecondFollowUp, clstreamfixture.AttributedResultLine("x", clstreamfixture.NotificationAttribution(3), 1, "0.1")), refusalMalformed},
		{"follow-up missing index", clstreamfixture.WithTraceLine(clstreamfixture.TraceFirstFollowUp, clstreamfixture.AttributedResultLine("x", `,"origin":{"kind":"task-notification"}`, 1, "0.1")), refusalMalformed},
		{"principal missing index", clstreamfixture.WithTraceLine(clstreamfixture.TracePrincipal, clstreamfixture.AttributedResultLine(clstreamfixture.TracePrincipalText, "", 12, "0.4747")), refusalMalformed},
		{"string index", clstreamfixture.WithTraceLine(clstreamfixture.TraceFirstFollowUp, clstreamfixture.AttributedResultLine("x", `,"result_index":"1","origin":{"kind":"task-notification"}`, 1, "0.1")), refusalMalformed},
		{"negative index", clstreamfixture.WithTraceLine(clstreamfixture.TracePrincipal, clstreamfixture.AttributedResultLine("x", `,"result_index":-1`, 1, "0.1")), refusalMalformed},
		{"origin not object", clstreamfixture.WithTraceLine(clstreamfixture.TraceFirstFollowUp, clstreamfixture.AttributedResultLine("x", `,"result_index":1,"origin":"task-notification"`, 1, "0.1")), refusalMalformed},
		{"duplicate origin key", clstreamfixture.WithTraceLine(clstreamfixture.TraceFirstFollowUp, clstreamfixture.AttributedResultLine("x", `,"result_index":1,"origin":{"kind":"task-notification","kind":"human"}`, 1, "0.1")), refusalMalformed},
		{"changed follow-up init", clstreamfixture.WithTraceLine(clstreamfixture.TraceFirstInit, strings.Replace(clstreamfixture.WriteInitLine(clsessionfixture.UUID), `"cwd":"/workspace"`, `"cwd":"/elsewhere"`, 1)), refusalMalformed},
		{"changed follow-up model", clstreamfixture.WithTraceLine(clstreamfixture.TraceSecondInit, strings.Replace(clstreamfixture.WriteInitLine(clsessionfixture.UUID), `"model":"claude-test"`, `"model":"claude-other"`, 1)), refusalMalformed},
		{"changed follow-up permission", clstreamfixture.WithTraceLine(clstreamfixture.TraceFirstInit, clstreamfixture.InitLine(clsessionfixture.UUID)), refusalMalformed},
		{"changed follow-up session", clstreamfixture.WithTraceLine(clstreamfixture.TraceSecondInit, clstreamfixture.WriteInitLine("123e4567-e89b-12d3-a456-426614174001")), refusalMalformed},
		{"repeated init in cycle", clstreamfixture.WithTraceLine(clstreamfixture.TraceFirstInit+1, clstreamfixture.WriteInitLine(clsessionfixture.UUID)), refusalMalformed},
		{"init after cycle messages", clstreamfixture.WithTraceLine(clstreamfixture.TraceSecondInit+2, clstreamfixture.WriteInitLine(clsessionfixture.UUID)), refusalMalformed},
		{"trailing message cycle", func(lines []string) []string { return append(lines, lines[clstreamfixture.TraceSecondInit+1]) }, refusalMalformed},
		{"trailing init cycle", func(lines []string) []string {
			return append(lines, clstreamfixture.WriteInitLine(clsessionfixture.UUID))
		}, refusalMalformed},
		{"follow-up failure", clstreamfixture.WithTraceLine(clstreamfixture.TraceFirstFollowUp, `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"`+clsessionfixture.UUID+`","errors":["failed"]`+clstreamfixture.NotificationAttribution(1)+`}`), refusalProviderFailed + ": error_during_execution: failed"},
		{"follow-up refusal", clstreamfixture.WithTraceLine(clstreamfixture.TraceFirstFollowUp, strings.Replace(clstreamfixture.AttributedResultLine("x", clstreamfixture.NotificationAttribution(1), 1, "0.1"), `"end_turn"`, `"refusal"`, 1)), refusalRefused},
		{"follow-up session", clstreamfixture.WithTraceLine(clstreamfixture.TraceFirstFollowUp, strings.Replace(clstreamfixture.AttributedResultLine("x", clstreamfixture.NotificationAttribution(1), 1, "0.1"), clsessionfixture.UUID, "123e4567-e89b-12d3-a456-426614174001", 1)), refusalMalformed},
	}
	// The advisory revision compares a repeated init on its authority only.
	advisory := map[string]string{"changed follow-up init": committedPrincipal, "changed follow-up model": committedPrincipal}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			requireRevisionVerdicts(t, func() []string { return test.mutate(clstreamfixture.NativeFollowUpTrace()) }, test.want, advisory[test.name])
		})
	}
}

// committedPrincipal marks a case that a revision commits with the principal
// answer.
const committedPrincipal = "committed-principal"

// requireRevisionVerdicts evaluates a trace under the frozen scoped and the
// current advisory workspace-write revisions. want is the exact frozen
// verdict; advisory, when set, is the current revision's different verdict.
func requireRevisionVerdicts(t *testing.T, lines func() []string, want, advisory string) {
	t.Helper()
	if advisory == "" {
		advisory = want
	}
	for _, revision := range []struct {
		interpreter predicate.Interpreter
		want        string
	}{{newScopedInterpreter(clcontract.WorkspaceWriteMode), want}, {NewWorkspaceWriteInterpreter(), advisory}} {
		interpretation, answer := evaluateWriteTrace(t, revision.interpreter, lines())
		version := revision.interpreter.Reference().Version
		if revision.want == committedPrincipal {
			wantAnswer := clstreamfixture.TracePrincipalText
			if revision.interpreter.Reference().Equal(clcontract.WorkspaceWriteReference()) {
				wantAnswer = expectedResponses(t, lines())
			}
			if interpretation.Verdict != task.VerdictCommitted || answer != wantAnswer {
				t.Fatalf("%s interpretation=%+v answer=%q", version, interpretation, answer)
			}
			continue
		}
		if interpretation.Verdict != task.VerdictRejected || interpretation.Refusal != revision.want || answer != "" {
			t.Fatalf("%s interpretation=%+v answer=%q want=%q", version, interpretation, answer, revision.want)
		}
	}
}

func TestAttributedCompletionAcceptsSingleAndBatchedResults(t *testing.T) {
	s := clsessionfixture.UUID
	batchedEmpty := clstreamfixture.AttributedResultLine("", clstreamfixture.NotificationAttribution(1), 0, "0.4747")
	tests := []struct {
		name  string
		lines []string
	}{
		{"legacy single result", []string{clstreamfixture.WriteInitLine(s), resultLine(s, clstreamfixture.TracePrincipalText)}},
		{"human indexed single result", []string{clstreamfixture.WriteInitLine(s), clstreamfixture.AttributedResultLine(clstreamfixture.TracePrincipalText, `,"result_index":0,"origin":{"kind":"human"}`, 1, "0.1")}},
		{"batched empty notification", []string{
			clstreamfixture.WriteInitLine(s), clstreamfixture.AttributedResultLine(clstreamfixture.TracePrincipalText, `,"result_index":0`, 3, "0.4"), batchedEmpty,
			clstreamfixture.WriteInitLine(s), clstreamfixture.AttributedResultLine("neutral", clstreamfixture.NotificationAttribution(2), 1, "0.5"),
			fmt.Sprintf(`{"type":"system","subtype":"status","session_id":%q,"status":"idle"}`, s),
		}},
		{"several acknowledgements before the answering turn", []string{
			clstreamfixture.WriteInitLine(s), clstreamfixture.AttributedResultLine(clstreamfixture.TracePrincipalText, `,"result_index":0`, 3, "0.4"), batchedEmpty,
			clstreamfixture.AttributedResultLine(" ", clstreamfixture.NotificationAttribution(2), 0, "0.4"), clstreamfixture.WriteInitLine(s),
			fmt.Sprintf(`{"type":"assistant","session_id":%q,"message":{"content":[{"type":"text","text":"neutral"}]}}`, s),
			clstreamfixture.AttributedResultLine("neutral", clstreamfixture.NotificationAttribution(3), 1, "0.5"),
		}},
		{"acknowledgement after the answering turn messages", []string{
			clstreamfixture.WriteInitLine(s), clstreamfixture.AttributedResultLine(clstreamfixture.TracePrincipalText, `,"result_index":0`, 3, "0.4"), clstreamfixture.WriteInitLine(s),
			fmt.Sprintf(`{"type":"assistant","session_id":%q,"message":{"content":[{"type":"text","text":"neutral"}]}}`, s),
			batchedEmpty, clstreamfixture.AttributedResultLine("neutral", clstreamfixture.NotificationAttribution(2), 1, "0.5"),
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			interpretation, answer := evaluateWriteTrace(t, NewWorkspaceWriteInterpreter(), test.lines)
			if interpretation.Verdict != task.VerdictCommitted || answer != expectedResponses(t, test.lines) {
				t.Fatalf("interpretation=%+v answer=%q", interpretation, answer)
			}
		})
	}
}

func withResultMetadata(index int, base, old, replacement string) func([]string) []string {
	return clstreamfixture.WithTraceLine(index, strings.Replace(base, old, replacement, 1))
}

func TestCompletionMetadataRejectsAbortedQueuedAndMalformedResults(t *testing.T) {
	principal := clstreamfixture.AttributedResultLine(clstreamfixture.TracePrincipalText, `,"result_index":0`, 12, "0.4747")
	followUp := clstreamfixture.AttributedResultLine("neutral follow-up", clstreamfixture.NotificationAttribution(1), 1, "0.4982")
	completed := `"terminal_reason":"completed"`
	queued := `"queued_turn_count":0`
	tests := []struct {
		name   string
		mutate func([]string) []string
		want   string
	}{
		{"principal aborted tools", withResultMetadata(clstreamfixture.TracePrincipal, principal, completed, `"terminal_reason":"aborted_tools"`), refusalProviderFailed + ": terminal_reason=aborted_tools"},
		{"principal aborted streaming", withResultMetadata(clstreamfixture.TracePrincipal, principal, completed, `"terminal_reason":"aborted_streaming"`), refusalProviderFailed + ": terminal_reason=aborted_streaming"},
		{"follow-up aborted tools", withResultMetadata(clstreamfixture.TraceFirstFollowUp, followUp, completed, `"terminal_reason":"aborted_tools"`), refusalProviderFailed + ": terminal_reason=aborted_tools"},
		{"second follow-up api error", withResultMetadata(clstreamfixture.TraceSecondFollowUp, clstreamfixture.AttributedResultLine("x", clstreamfixture.NotificationAttribution(2), 1, "0.5157"), completed, `"terminal_reason":"api_error"`), refusalProviderFailed + ": terminal_reason=api_error"},
		{"principal undocumented terminal", withResultMetadata(clstreamfixture.TracePrincipal, principal, completed, `"terminal_reason":"paused"`), refusalMalformed},
		{"principal terminal not string", withResultMetadata(clstreamfixture.TracePrincipal, principal, completed, `"terminal_reason":1`), refusalMalformed},
		{"principal terminal null", withResultMetadata(clstreamfixture.TracePrincipal, principal, completed, `"terminal_reason":null`), refusalMalformed},
		{"principal queued human input", withResultMetadata(clstreamfixture.TracePrincipal, principal, queued, `"queued_turn_count":1`), refusalIncomplete},
		{"follow-up queued human input", withResultMetadata(clstreamfixture.TraceFirstFollowUp, followUp, queued, `"queued_turn_count":2`), refusalIncomplete},
		{"queued negative", withResultMetadata(clstreamfixture.TracePrincipal, principal, queued, `"queued_turn_count":-1`), refusalMalformed},
		{"queued string", withResultMetadata(clstreamfixture.TraceFirstFollowUp, followUp, queued, `"queued_turn_count":"0"`), refusalMalformed},
		{"queued null", withResultMetadata(clstreamfixture.TracePrincipal, principal, queued, `"queued_turn_count":null`), refusalMalformed},
		{"principal origin null", withResultMetadata(clstreamfixture.TracePrincipal, principal, `,"result_index":0`, `,"result_index":0,"origin":null`), refusalMalformed},
		{"result index null", withResultMetadata(clstreamfixture.TracePrincipal, principal, `,"result_index":0`, `,"result_index":null`), refusalMalformed},
	}
	// The advisory revision reports an undocumented reason as unsupported.
	advisory := map[string]string{"principal undocumented terminal": refusalUnsupportedCompletion}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			requireRevisionVerdicts(t, func() []string { return test.mutate(clstreamfixture.NativeFollowUpTrace()) }, test.want, advisory[test.name])
		})
	}
}

func TestEmptyFollowUpsSettleOnlyAsZeroTurnBatchAcknowledgements(t *testing.T) {
	empty := clstreamfixture.AttributedResultLine("", clstreamfixture.NotificationAttribution(1), 1, "0.4982")
	ack := clstreamfixture.AttributedResultLine("", clstreamfixture.NotificationAttribution(3), 0, "0.5157")
	appendAck := func(line string) func([]string) []string {
		return func(lines []string) []string { return append(lines, line) }
	}
	tests := []struct {
		name   string
		mutate func([]string) []string
		want   string
	}{
		{"empty with turns", clstreamfixture.WithTraceLine(clstreamfixture.TraceFirstFollowUp, empty), refusalIncomplete},
		{"blank with turns", clstreamfixture.WithTraceLine(clstreamfixture.TraceFirstFollowUp, clstreamfixture.AttributedResultLine("  ", clstreamfixture.NotificationAttribution(1), 2, "0.4982")), refusalIncomplete},
		{"empty without turns", withResultMetadata(clstreamfixture.TraceFirstFollowUp, empty, `,"num_turns":1`, ""), refusalIncomplete},
		{"empty with malformed turns", withResultMetadata(clstreamfixture.TraceFirstFollowUp, empty, `"num_turns":1`, `"num_turns":"0"`), refusalIncomplete},
		{"missing answer with turns", withResultMetadata(clstreamfixture.TraceFirstFollowUp, empty, `"result":"",`, ""), refusalIncomplete},
		{"acknowledgement at EOF", appendAck(ack), refusalIncomplete},
		{"aborted acknowledgement", appendAck(strings.Replace(ack, `"terminal_reason":"completed"`, `"terminal_reason":"aborted_tools"`, 1)), refusalProviderFailed + ": terminal_reason=aborted_tools"},
		{"acknowledgement inside an open cycle at EOF", clstreamfixture.WithTraceLine(clstreamfixture.TraceSecondFollowUp, clstreamfixture.AttributedResultLine("", clstreamfixture.NotificationAttribution(2), 0, "0.5157")), refusalMalformed},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			interpretation, answer := evaluateWriteTrace(t, NewWorkspaceWriteInterpreter(), test.mutate(clstreamfixture.NativeFollowUpTrace()))
			if interpretation.Verdict != task.VerdictRejected || interpretation.Refusal != test.want || answer != "" {
				t.Fatalf("interpretation=%+v answer=%q want=%q", interpretation, answer, test.want)
			}
		})
	}
}

func TestFollowUpUsageFaultsWarnWithoutReplacingPrincipalAnswer(t *testing.T) {
	badUsage := strings.Replace(clstreamfixture.AttributedResultLine("x", clstreamfixture.NotificationAttribution(2), 1, "0.5157"), `"usage":{"input_tokens":12,"output_tokens":8}`, `"usage":"unavailable"`, 1)
	interpretation, answer := evaluateWriteTrace(t, NewWorkspaceWriteInterpreter(), clstreamfixture.WithTraceLine(clstreamfixture.TraceSecondFollowUp, badUsage)(clstreamfixture.NativeFollowUpTrace()))
	if interpretation.Verdict != task.VerdictCommitted || answer != expectedResponses(t, clstreamfixture.WithTraceLine(clstreamfixture.TraceSecondFollowUp, badUsage)(clstreamfixture.NativeFollowUpTrace())) || len(interpretation.Diagnostics) != 1 || interpretation.Diagnostics[0].Code != "optional_usage_unavailable" {
		t.Fatalf("interpretation=%+v answer=%q", interpretation, answer)
	}
	for _, usage := range interpretation.Usage {
		if usage.Reliability != taskusage.UsageReliabilityUnreliable {
			t.Fatalf("settled usage fault was not marked unreliable: %+v", usage)
		}
	}
	noCost := strings.Replace(clstreamfixture.AttributedResultLine("x", clstreamfixture.NotificationAttribution(2), 1, "0.5157"), `,"total_cost_usd":0.5157`, "", 1)
	interpretation, _ = evaluateWriteTrace(t, NewWorkspaceWriteInterpreter(), clstreamfixture.WithTraceLine(clstreamfixture.TraceSecondFollowUp, noCost)(clstreamfixture.NativeFollowUpTrace()))
	if interpretation.Verdict != task.VerdictCommitted || slices.ContainsFunc(interpretation.Usage, func(usage taskusage.UsageMetadata) bool { return usage.EstimatedCostUSD != nil }) {
		t.Fatalf("stale principal cumulative cost was reported as the settled total: %+v", interpretation.Usage)
	}
}

func TestAttributedContractVersionsCompletionPolicy(t *testing.T) {
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		current, previous := clcontract.ContractForMode(mode), clcontract.PreAttributionNativeContractForMode(mode)
		if !strings.Contains(current, `"completion_attribution":`) || strings.Contains(previous, "completion_attribution") ||
			strings.Contains(current, "one successful result,") || strings.Contains(current, "exactly one result object") {
			t.Fatalf("%s contract does not version completion attribution: %s", mode, current)
		}
		if clcontract.ReferenceForMode(mode).Equal(clcontract.PreAttributionReferenceForMode(mode)) || clcontract.ReferenceForMode(mode).Equal(clcontract.ScopedReference(mode)) {
			t.Fatalf("%s attributed reference reused a frozen digest", mode)
		}
	}
	for _, test := range []struct {
		ref  predicateref.PredicateRef
		want string
	}{
		{clcontract.PreAttributionReferenceForMode(clcontract.Mode), "f1c0aa32cf4b089214f2ac727a5510dde46c923066cccfffb2a912069af3c455"},
		{clcontract.PreAttributionReferenceForMode(clcontract.WorkspaceWriteMode), "dc2c8fb5cef5a1acc568e890705c28add52596398f731b0142284ef176d2e58a"},
	} {
		if test.ref.SHA256 != test.want {
			t.Fatalf("pre-attribution digest changed: %+v want=%s", test.ref, test.want)
		}
	}
	if clcontract.ReferenceForMode(clcontract.Mode).Version != "native-permissions-v7" || clcontract.ReferenceForMode(clcontract.WorkspaceWriteMode).Version != "native-permissions-v8" ||
		clcontract.ScopedReference(clcontract.Mode).Version != "native-permissions-v4" || clcontract.ScopedReference(clcontract.WorkspaceWriteMode).Version != "native-permissions-v5" {
		t.Fatalf("attributed versions=%+v %+v", clcontract.ReferenceForMode(clcontract.Mode), clcontract.ReferenceForMode(clcontract.WorkspaceWriteMode))
	}
}
