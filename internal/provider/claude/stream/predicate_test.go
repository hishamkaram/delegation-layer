package stream

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clidentity "github.com/hishamkaram/delegation-layer/internal/provider/claude/identity"
	clevidence "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/evidencefixture"
	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
	clstreamfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/streamfixture"
	clresult "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream/internal/result"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

func TestCurrentNativeInterpreterRecoversHistoricalWireWithoutChangingSeal(t *testing.T) {
	stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), resultLine(clsessionfixture.UUID, "recovered"))
	historical := newHistoricalNativeInterpreter(clcontract.Mode)
	seal := clevidence.Seal(stdout, historical.Reference())
	input := predicate.Input{Seal: seal, ExpectedSession: tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}}
	current := NewInterpreter()
	recoverable, ok := current.(interface {
		Target() predicateref.PredicateRef
		CanRecover(predicateref.PredicateRef) bool
		Recover(predicate.Input, predicate.Evidence, io.Writer) (taskinterpretation.Interpretation, error)
	})
	if !ok || !recoverable.CanRecover(historical.Reference()) || recoverable.CanRecover(current.Reference()) {
		t.Fatal("current native interpreter recovery mapping is incorrect")
	}
	var answer bytes.Buffer
	interpretation, err := recoverable.Recover(input, &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || interpretation.Verdict != task.VerdictCommitted || answer.String() != "recovered" || !input.Seal.Predicate.Equal(historical.Reference()) {
		t.Fatalf("recovery interpretation=%+v answer=%q err=%v seal=%+v", interpretation, answer.String(), err, input.Seal.Predicate)
	}
}

func TestSuccessSelectsOnlyTopLevelResultAndPreservesAnswerBytes(t *testing.T) {
	sessionID, err := clidentity.FreshSessionID(clsessionfixture.RootID, clsessionfixture.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	answerText := " final\nanswer ☃ "
	stdout := clstreamfixture.JSONL(
		clstreamfixture.InitLine(sessionID),
		fmt.Sprintf(`{"type":"assistant","parent_tool_use_id":"subagent-1","session_id":%q,"message":{"content":[{"type":"text","text":"nested text is not an answer"}]}}`, sessionID),
		`{"type":"telemetry.snapshot","payload":{"large":"ignored"}}`,
		resultLine(sessionID, answerText),
		`{"type":"system","subtype":"status","status":"finished"}`,
	)
	var answer bytes.Buffer
	interpretation, err := NewInterpreter().Evaluate(claudeInput(stdout), &clevidence.Evidence{Stdout: stdout, Stderr: []byte("diagnostic\n")}, &answer)
	if err != nil {
		t.Fatal(err)
	}
	assertClaudeSuccess(t, interpretation, answer.String(), answerText, sessionID)
}

func assertClaudeSuccess(t *testing.T, interpretation taskinterpretation.Interpretation, answer, wantAnswer, sessionID string) {
	t.Helper()
	if interpretation.Verdict != task.VerdictCommitted || interpretation.Refusal != "" || answer != wantAnswer {
		t.Fatalf("interpretation=%+v answer=%q", interpretation, answer)
	}
	wantSession := tasksession.SessionIdentity{Provider: clcontract.Provider, ConversationID: sessionID}
	if interpretation.Session == nil || *interpretation.Session != wantSession {
		t.Fatalf("session=%+v want=%+v", interpretation.Session, wantSession)
	}
	assertClaudeUsage(t, interpretation.Usage)
	if err := taskinterpretation.ValidateInterpretation(interpretation); err != nil {
		t.Fatalf("interpretation validation: %v", err)
	}
}

func assertClaudeUsage(t *testing.T, usage []taskusage.UsageMetadata) {
	t.Helper()
	if len(usage) != 2 {
		t.Fatalf("usage=%+v", usage)
	}
	mainUsage := usage[0]
	if mainUsage.Scope != taskusage.UsageScopeMainAgent || mainUsage.Source != taskusage.UsageSourceProviderEnvelope || mainUsage.Reliability != taskusage.UsageReliabilityReported || mainUsage.Model == nil || *mainUsage.Model != "claude-test" {
		t.Fatalf("main usage=%+v", mainUsage)
	}
	assertClaudeInt64(t, "input", mainUsage.InputTokens, 12)
	assertClaudeInt64(t, "cache read", mainUsage.CacheReadTokens, 3)
	assertClaudeInt64(t, "cache write", mainUsage.CacheCreationTokens, 2)
	assertClaudeInt64(t, "output", mainUsage.OutputTokens, 8)
	if mainUsage.TotalTokens != nil {
		t.Fatalf("provider did not report a total but one was synthesized: %+v", mainUsage)
	}
	if mainUsage.DurationSeconds == nil || *mainUsage.DurationSeconds != "1.5" {
		t.Fatalf("duration=%+v", mainUsage.DurationSeconds)
	}
	assertClaudeWholeTreeUsage(t, usage)
}

func assertClaudeWholeTreeUsage(t *testing.T, usage []taskusage.UsageMetadata) {
	t.Helper()
	if usage[1].Scope != taskusage.UsageScopeWholeTree || usage[1].EstimatedCostUSD == nil || *usage[1].EstimatedCostUSD != "0.0012" {
		t.Fatalf("aggregate usage=%+v", usage[1])
	}
}

func TestUnknownTelemetryIsToleratedButUnknownLifecycleRejects(t *testing.T) {
	sessionID := clsessionfixture.UUID
	accepted := clstreamfixture.JSONL(clstreamfixture.InitLine(sessionID), `{"type":"status.snapshot","payload":{"attempt":1}}`, resultLine(sessionID, "accepted"), fmt.Sprintf(`{"type":"system","subtype":"status","session_id":%q}`, sessionID))
	var answer bytes.Buffer
	interp, err := NewInterpreter().Evaluate(claudeContinuationInput(accepted, sessionID), &clevidence.Evidence{Stdout: accepted}, &answer)
	if err != nil || interp.Verdict != task.VerdictCommitted || answer.String() != "accepted" {
		t.Fatalf("telemetry interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
	for _, lifecycle := range []string{"turn.stopped", "thread.finished", "session.aborted"} {
		t.Run(lifecycle, func(t *testing.T) {
			stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(sessionID), resultLine(sessionID, "ambiguous"), fmt.Sprintf(`{"type":%q}`, lifecycle))
			var answer bytes.Buffer
			nestedInterp, nestedErr := NewInterpreter().Evaluate(claudeContinuationInput(stdout, sessionID), &clevidence.Evidence{Stdout: stdout}, &answer)
			if nestedErr != nil || nestedInterp.Verdict != task.VerdictRejected || nestedInterp.Refusal != refusalMalformed || answer.Len() != 0 {
				t.Fatalf("lifecycle interpretation=%+v answer=%q err=%v", nestedInterp, answer.String(), nestedErr)
			}
		})
	}
	conflictingSystem := clstreamfixture.JSONL(clstreamfixture.InitLine(sessionID), resultLine(sessionID, "answer"), `{"type":"system","subtype":"status","session_id":"123e4567-e89b-12d3-a456-426614174001"}`)
	var conflictingAnswer bytes.Buffer
	interp, err = NewInterpreter().Evaluate(claudeContinuationInput(conflictingSystem, sessionID), &clevidence.Evidence{Stdout: conflictingSystem}, &conflictingAnswer)
	if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != refusalMalformed {
		t.Fatalf("conflicting system interpretation=%+v err=%v", interp, err)
	}
}

func TestInitPolicyAndExactFieldNamesAreRequired(t *testing.T) {
	cases := []struct {
		name string
		init string
		want string
		// advisoryCommits marks advisory init metadata the current revision ignores.
		advisoryCommits bool
	}{
		{name: "permission mode", init: strings.Replace(clstreamfixture.InitLine(clsessionfixture.UUID), `"permissionMode":"plan"`, `"permissionMode":"default"`, 1), want: refusalMalformed},
		{name: "wrong case type", init: strings.Replace(clstreamfixture.InitLine(clsessionfixture.UUID), `"type"`, `"Type"`, 1), want: refusalMalformed},
		{name: "wrong case session", init: strings.Replace(clstreamfixture.InitLine(clsessionfixture.UUID), `"session_id"`, `"Session_ID"`, 1), want: refusalMalformed},
		{name: "wrong case api key source", init: strings.Replace(clstreamfixture.InitLine(clsessionfixture.UUID), `"apiKeySource"`, `"apikeysource"`, 1), want: refusalMalformed, advisoryCommits: true},
		{name: "wrong case is_error", init: clstreamfixture.InitLine(clsessionfixture.UUID), want: refusalMalformed},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			stdout := clstreamfixture.JSONL(testCase.init, resultLine(clsessionfixture.UUID, "answer"))
			if testCase.name == "wrong case is_error" {
				stdout = clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), strings.Replace(resultLine(clsessionfixture.UUID, "answer"), `"is_error"`, `"Is_Error"`, 1))
			}
			interp, answer := evaluateRevisionStdout(t, newScopedInterpreter(clcontract.Mode), stdout)
			if interp.Verdict != task.VerdictRejected || interp.Refusal != testCase.want || answer != "" {
				t.Fatalf("scoped interpretation=%+v answer=%q", interp, answer)
			}
			interp, answer = evaluateRevisionStdout(t, NewInterpreter(), stdout)
			if testCase.advisoryCommits != (interp.Verdict == task.VerdictCommitted && answer == "answer") ||
				(!testCase.advisoryCommits && (interp.Refusal != testCase.want || answer != "")) {
				t.Fatalf("current interpretation=%+v answer=%q", interp, answer)
			}
		})
	}
}

func TestNativeInterpreterAcceptsProviderOwnedPolicyFields(t *testing.T) {
	init := strings.Replace(clstreamfixture.InitLine(clsessionfixture.UUID), `"apiKeySource":"none"`, `"apiKeySource":"oauth"`, 1)
	init = strings.Replace(init, `"tools":["Read","Glob","Grep"]`, `"tools":["Read","Glob","Grep","Write","Bash"]`, 1)
	init = strings.Replace(init, `"mcp_servers":[]`, `"mcp_servers":[{"name":"native-server","status":"connected"}]`, 1)
	toolUse := fmt.Sprintf(`{"type":"assistant","session_id":%q,"message":{"content":[{"type":"tool_use","id":"native-tool","name":"Bash","input":{"command":"true"}}]}}`, clsessionfixture.UUID)
	stdout := clstreamfixture.JSONL(init, toolUse, resultLine(clsessionfixture.UUID, "answer"))
	var answer bytes.Buffer
	interp, err := NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || interp.Verdict != task.VerdictCommitted || answer.String() != "answer" {
		t.Fatalf("native provider-owned fields were rejected: interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
}

func TestHistoricalNativeInterpreterAcceptsRecordedDontAskPolicy(t *testing.T) {
	stdout := clstreamfixture.JSONL(clstreamfixture.LegacyInitLine(clsessionfixture.UUID), resultLine(clsessionfixture.UUID, "answer"))
	var answer bytes.Buffer
	seal := clevidence.Seal(stdout, clcontract.LegacyNativeReferenceForMode(clcontract.Mode))
	input := predicate.Input{Seal: seal, ExpectedSession: tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}}
	interp, err := newLegacyNativeInterpreter().Evaluate(input, &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || interp.Verdict != task.VerdictCommitted || answer.String() != "answer" {
		t.Fatalf("historical native interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
}

func TestChangedCLIReportedVersionIsAccepted(t *testing.T) {
	stdout := clstreamfixture.JSONL(strings.Replace(clstreamfixture.InitLine(clsessionfixture.UUID), clcontract.Version, "9.9.9", 1), resultLine(clsessionfixture.UUID, "answer"))
	var answer bytes.Buffer
	interp, err := NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || interp.Verdict != task.VerdictCommitted || answer.String() != "answer" {
		t.Fatalf("changed CLI version was rejected: interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
}

func TestWorkspaceWriteInterpreterAcceptsNativeWriteProfile(t *testing.T) {
	stdout := clstreamfixture.JSONL(clstreamfixture.WriteInitLine(clsessionfixture.UUID), resultLine(clsessionfixture.UUID, "edited"))
	var answer bytes.Buffer
	seal := clevidence.Seal(stdout, clcontract.WorkspaceWriteReference())
	input := predicate.Input{Seal: seal, ExpectedSession: tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}}
	interp, err := NewWorkspaceWriteInterpreter().Evaluate(input, &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || interp.Verdict != task.VerdictCommitted || answer.String() != "edited" {
		t.Fatalf("workspace-write interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
}

func TestHistoricalNativeWorkspaceWriteInterpreterAcceptsRecordedAcceptEdits(t *testing.T) {
	stdout := clstreamfixture.JSONL(clstreamfixture.LegacyWriteInitLine(clsessionfixture.UUID), resultLine(clsessionfixture.UUID, "edited"))
	var answer bytes.Buffer
	seal := clevidence.Seal(stdout, clcontract.LegacyNativeReferenceForMode(clcontract.WorkspaceWriteMode))
	input := predicate.Input{Seal: seal, ExpectedSession: tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}}
	interp, err := newLegacyNativeWorkspaceWriteInterpreter().Evaluate(input, &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || interp.Verdict != task.VerdictCommitted || answer.String() != "edited" {
		t.Fatalf("historical workspace-write interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
}

func TestLegacyPortableWorkspaceWriteInterpreterAcceptsRecordedAcceptEdits(t *testing.T) {
	stdout := clstreamfixture.JSONL(clstreamfixture.LegacyWriteInitLine(clsessionfixture.UUID), resultLine(clsessionfixture.UUID, "edited"))
	var answer bytes.Buffer
	seal := clevidence.Seal(stdout, clcontract.LegacyPortableReferenceForMode(clcontract.WorkspaceWriteMode))
	input := predicate.Input{Seal: seal, ExpectedSession: tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}}
	interp, err := newLegacyPortableInterpreter(clcontract.WorkspaceWriteMode).Evaluate(input, &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || interp.Verdict != task.VerdictCommitted || answer.String() != "edited" {
		t.Fatalf("historical portable workspace-write interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
}

func TestLegacyPortableWorkspaceWriteInterpreterRejectsNewBypassPermissions(t *testing.T) {
	stdout := clstreamfixture.JSONL(clstreamfixture.WriteInitLine(clsessionfixture.UUID), resultLine(clsessionfixture.UUID, "edited"))
	seal := clevidence.Seal(stdout, clcontract.LegacyPortableReferenceForMode(clcontract.WorkspaceWriteMode))
	interp, err := newLegacyPortableInterpreter(clcontract.WorkspaceWriteMode).Evaluate(predicate.Input{Seal: seal, ExpectedSession: tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}}, &clevidence.Evidence{Stdout: stdout}, &bytes.Buffer{})
	if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != refusalMalformed {
		t.Fatalf("new native workspace-write permission was accepted by legacy portable interpreter=%+v err=%v", interp, err)
	}
}

func TestWorkspaceWriteInterpretersRejectMismatchedNativePermissionModes(t *testing.T) {
	tests := []struct {
		name        string
		interpreter predicate.Interpreter
		reference   predicateref.PredicateRef
		stdout      []byte
	}{
		{
			name:        "current interpreter accepts only bypassPermissions",
			interpreter: NewWorkspaceWriteInterpreter(),
			reference:   clcontract.WorkspaceWriteReference(),
			stdout:      clstreamfixture.JSONL(clstreamfixture.LegacyWriteInitLine(clsessionfixture.UUID), resultLine(clsessionfixture.UUID, "edited")),
		},
		{
			name:        "historical interpreter accepts only acceptEdits",
			interpreter: newLegacyNativeWorkspaceWriteInterpreter(),
			reference:   clcontract.LegacyNativeReferenceForMode(clcontract.WorkspaceWriteMode),
			stdout:      clstreamfixture.JSONL(clstreamfixture.WriteInitLine(clsessionfixture.UUID), resultLine(clsessionfixture.UUID, "edited")),
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			seal := clevidence.Seal(test.stdout, test.reference)
			interp, err := test.interpreter.Evaluate(predicate.Input{Seal: seal, ExpectedSession: tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}}, &clevidence.Evidence{Stdout: test.stdout}, &bytes.Buffer{})
			if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != refusalMalformed {
				t.Fatalf("mismatched permission interpretation=%+v err=%v", interp, err)
			}
		})
	}
}

func TestWorkspaceWriteInterpreterRejectsReadOnlyInit(t *testing.T) {
	stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), resultLine(clsessionfixture.UUID, "answer"))
	seal := clevidence.Seal(stdout, clcontract.WorkspaceWriteReference())
	interp, err := NewWorkspaceWriteInterpreter().Evaluate(predicate.Input{Seal: seal, ExpectedSession: tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}}, &clevidence.Evidence{Stdout: stdout}, &bytes.Buffer{})
	if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != refusalMalformed {
		t.Fatalf("read-only init accepted by workspace interpreter=%+v err=%v", interp, err)
	}
}

func TestWorkspaceWriteInterpreterAcceptsEditToolEvent(t *testing.T) {
	edit := `{"type":"assistant","message":{"content":[{"type":"tool_use","id":"tool-1","name":"Edit","input":{"file_path":"/workspace/file.txt","old_string":"before","new_string":"after"}}]},"session_id":"` + clsessionfixture.UUID + `"}`
	stdout := clstreamfixture.JSONL(clstreamfixture.WriteInitLine(clsessionfixture.UUID), edit, resultLine(clsessionfixture.UUID, "edited"))
	var answer bytes.Buffer
	seal := clevidence.Seal(stdout, clcontract.WorkspaceWriteReference())
	interp, err := NewWorkspaceWriteInterpreter().Evaluate(predicate.Input{Seal: seal, ExpectedSession: tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}}, &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || interp.Verdict != task.VerdictCommitted || answer.String() != "edited" {
		t.Fatalf("workspace edit event interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
}

func TestResultErrorsRefusalLimitsAndMissingTerminalReject(t *testing.T) {
	for _, subtype := range []string{clresult.ErrorDuringExecution, clresult.ErrorMaxTurns, clresult.ErrorMaxBudget, clresult.ErrorMaxStructuredOutputRetries} {
		t.Run(subtype, func(t *testing.T) {
			stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), errorResultLine(clsessionfixture.UUID, subtype, "provider failed"))
			var answer bytes.Buffer
			interp, err := NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{Stdout: stdout}, &answer)
			if err != nil || interp.Verdict != task.VerdictRejected || !strings.HasPrefix(interp.Refusal, refusalProviderFailed) || !strings.Contains(interp.Refusal, "provider failed") {
				t.Fatalf("interpretation=%+v err=%v", interp, err)
			}
		})
	}
	cases := []struct {
		name string
		line []byte
		want string
	}{
		{name: "missing result", line: []byte(clstreamfixture.InitLine(clsessionfixture.UUID)), want: refusalIncomplete},
		{name: "assistant only", line: []byte(clstreamfixture.InitLine(clsessionfixture.UUID) + "\n" + `{"type":"assistant","message":{"content":[{"type":"text","text":"answer"}]}}`), want: refusalIncomplete},
		{name: "empty success", line: clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), resultLine(clsessionfixture.UUID, " \n\t")), want: refusalEmpty},
		{name: "max tokens", line: clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), strings.Replace(resultLine(clsessionfixture.UUID, "partial"), `"end_turn"`, `"max_tokens"`, 1)), want: refusalIncomplete},
		{name: "refusal", line: clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), strings.Replace(resultLine(clsessionfixture.UUID, "declined"), `"end_turn"`, `"refusal"`, 1)), want: refusalRefused},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			stdout := testCase.line
			var answer bytes.Buffer
			interp, err := NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{Stdout: stdout}, &answer)
			if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != testCase.want || answer.Len() != 0 {
				t.Fatalf("interpretation=%+v err=%v", interp, err)
			}
		})
	}
	successWithDiagnostic := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), `{"type":"result","subtype":"success","is_error":false,"result":"answer","errors":["unexpected failure"],"session_id":"`+clsessionfixture.UUID+`"}`)
	var answer bytes.Buffer
	interp, err := NewInterpreter().Evaluate(claudeContinuationInput(successWithDiagnostic, clsessionfixture.UUID), &clevidence.Evidence{Stdout: successWithDiagnostic}, &answer)
	if err != nil || interp.Verdict != task.VerdictRejected || !strings.HasPrefix(interp.Refusal, refusalProviderFailed) || answer.Len() != 0 {
		t.Fatalf("success diagnostic interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
}

func TestResultRequiresExactBooleanAndRejectsAnyErrorEntry(t *testing.T) {
	success := resultLine(clsessionfixture.UUID, "answer")
	cases := []struct {
		name   string
		result string
		want   string
	}{
		{name: "null is_error", result: strings.Replace(success, `"is_error":false`, `"is_error":null`, 1), want: refusalMalformed},
		{name: "null errors", result: strings.Replace(success, `,"session_id":`, `,"errors":null,"session_id":`, 1), want: refusalMalformed},
		{name: "null diagnostic", result: resultLineWithErrors(success, `null`), want: refusalMalformed},
		{name: "trailing null diagnostic", result: resultLineWithErrors(success, `"error",null`), want: refusalMalformed},
		{name: "empty diagnostic", result: resultLineWithErrors(success, `""`), want: refusalProviderFailed},
		{name: "whitespace diagnostic", result: resultLineWithErrors(success, `" "`), want: refusalProviderFailed},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), testCase.result)
			interp, err := NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{Stdout: stdout}, &bytes.Buffer{})
			if err != nil || interp.Verdict != task.VerdictRejected || !strings.HasPrefix(interp.Refusal, testCase.want) {
				t.Fatalf("interpretation=%+v want refusal prefix=%q err=%v", interp, testCase.want, err)
			}
		})
	}
	emptyErrors := strings.Replace(success, `,"session_id":`, `,"errors":[],"session_id":`, 1)
	stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), emptyErrors)
	var answer bytes.Buffer
	interp, err := NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || interp.Verdict != task.VerdictCommitted || answer.String() != "answer" {
		t.Fatalf("empty errors interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
}

func TestModelNamesRejectUsageInvalidWhitespace(t *testing.T) {
	cases := []struct {
		name   string
		stdout []byte
		valid  bool
	}{
		{
			name:  "init model",
			valid: false,
			stdout: clstreamfixture.JSONL(
				strings.Replace(clstreamfixture.InitLine(clsessionfixture.UUID), `"model":"claude-test"`, `"model":" claude-test "`, 1),
				resultLine(clsessionfixture.UUID, "answer"),
			),
		},
		{
			name:  "modelUsage key",
			valid: true,
			stdout: clstreamfixture.JSONL(
				clstreamfixture.InitLine(clsessionfixture.UUID),
				strings.Replace(resultLine(clsessionfixture.UUID, "answer"), `"modelUsage":{"claude-test":`, `"modelUsage":{" claude-test ":`, 1),
			),
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			// The scoped revision requires a valid init model; the current
			// revision drops it as advisory metadata (see advisory_test.go).
			var answer bytes.Buffer
			interp, err := newScopedInterpreter(clcontract.Mode).Evaluate(clevidence.Input(testCase.stdout, clcontract.ScopedReference(clcontract.Mode)), &clevidence.Evidence{Stdout: testCase.stdout}, &answer)
			if testCase.valid {
				if err != nil || interp.Verdict != task.VerdictCommitted || answer.String() != "answer" {
					t.Fatalf("optional model usage interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
				}
				return
			}
			if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != refusalMalformed || answer.Len() != 0 {
				t.Fatalf("interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
			}
		})
	}
}

func TestInterruptionAndUnknownStopReasonsCannotPublish(t *testing.T) {
	for _, subtype := range []string{"interrupted", "error", "cancel", "timeout", "timed_out", "refusal"} {
		t.Run("system-"+subtype, func(t *testing.T) {
			stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), fmt.Sprintf(`{"type":"system","subtype":%q}`, subtype), resultLine(clsessionfixture.UUID, "answer"))
			interp, err := NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{Stdout: stdout}, &bytes.Buffer{})
			if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != refusalMalformed {
				t.Fatalf("interpretation=%+v err=%v", interp, err)
			}
		})
	}
	for _, subtype := range []string{"timeout", "timed_out", "refusal"} {
		t.Run("system-after-result-"+subtype, func(t *testing.T) {
			stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), resultLine(clsessionfixture.UUID, "answer"), fmt.Sprintf(`{"type":"system","subtype":%q}`, subtype))
			interp, err := NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{Stdout: stdout}, &bytes.Buffer{})
			if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != refusalMalformed {
				t.Fatalf("interpretation=%+v err=%v", interp, err)
			}
		})
	}
	for _, testCase := range []struct {
		name       string
		stopReason string
		want       string
		advisory   string
	}{
		{name: "interrupted stop", stopReason: "interrupted", want: refusalProviderFailed, advisory: refusalProviderFailed},
		{name: "unknown stop", stopReason: "unknown", want: refusalMalformed, advisory: refusalUnsupportedCompletion},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			result := strings.Replace(resultLine(clsessionfixture.UUID, "answer"), `"end_turn"`, fmt.Sprintf("%q", testCase.stopReason), 1)
			stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), result)
			if interp, _ := evaluateRevisionStdout(t, newScopedInterpreter(clcontract.Mode), stdout); interp.Verdict != task.VerdictRejected || interp.Refusal != testCase.want {
				t.Fatalf("scoped interpretation=%+v want=%q", interp, testCase.want)
			}
			if interp, _ := evaluateRevisionStdout(t, NewInterpreter(), stdout); interp.Verdict != task.VerdictRejected || interp.Refusal != testCase.advisory {
				t.Fatalf("current interpretation=%+v want=%q", interp, testCase.advisory)
			}
		})
	}
}

func TestSubstantiveUserEventAfterResultCannotPublish(t *testing.T) {
	stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), resultLine(clsessionfixture.UUID, "answer"), fmt.Sprintf(`{"type":"user","session_id":%q,"message":{"content":[]}}`, clsessionfixture.UUID))
	interp, err := NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{Stdout: stdout}, &bytes.Buffer{})
	if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != refusalMalformed {
		t.Fatalf("interpretation=%+v err=%v", interp, err)
	}
}

func TestNativeToolUseNamesAreProviderOwned(t *testing.T) {
	stdout := clstreamfixture.JSONL(
		clstreamfixture.InitLine(clsessionfixture.UUID),
		fmt.Sprintf(`{"type":"assistant","session_id":%q,"message":{"content":[{"type":"tool_use","id":"blocked","name":"Bash","input":{"command":"true"}}]}}`, clsessionfixture.UUID),
		resultLine(clsessionfixture.UUID, "answer"),
	)
	var answer bytes.Buffer
	interp, err := NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || interp.Verdict != task.VerdictCommitted || answer.String() != "answer" {
		t.Fatalf("native tool interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
}

func TestLegacyPortableInterpreterRetainsToolRestriction(t *testing.T) {
	stdout := clstreamfixture.JSONL(
		clstreamfixture.LegacyInitLine(clsessionfixture.UUID),
		fmt.Sprintf(`{"type":"assistant","session_id":%q,"message":{"content":[{"type":"tool_use","id":"blocked","name":"Bash","input":{"command":"true"}}]}}`, clsessionfixture.UUID),
		resultLine(clsessionfixture.UUID, "answer"),
	)
	var answer bytes.Buffer
	seal := clevidence.Seal(stdout, clcontract.LegacyPortableReferenceForMode(clcontract.Mode))
	interp, err := newLegacyPortableInterpreter(clcontract.Mode).Evaluate(predicate.Input{Seal: seal, ExpectedSession: tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}}, &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != refusalMalformed || answer.Len() != 0 {
		t.Fatalf("legacy tool restriction changed: interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
}

func TestPreInitMessageAndConflictingIdentityCannotPublish(t *testing.T) {
	preInitSession := "123e4567-e89b-12d3-a456-426614174001"
	stdout := clstreamfixture.JSONL(
		fmt.Sprintf(`{"type":"user","session_id":%q,"message":{"content":[{"type":"text","text":"before init"}]}}`, preInitSession),
		clstreamfixture.InitLine(clsessionfixture.UUID),
		resultLine(clsessionfixture.UUID, "answer"),
	)
	var answer bytes.Buffer
	interp, err := NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != refusalMalformed || answer.Len() != 0 {
		t.Fatalf("pre-init message interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
}

func TestPermissionDenialsRequireObjectEntries(t *testing.T) {
	for _, entry := range []string{"null", "1", `"denied"`} {
		t.Run(entry, func(t *testing.T) {
			result := strings.Replace(resultLine(clsessionfixture.UUID, "answer"), `,"session_id":`, `,"permission_denials":[`+entry+`],"session_id":`, 1)
			stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), result)
			var answer bytes.Buffer
			interp, err := NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{Stdout: stdout}, &answer)
			if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != refusalMalformed || answer.Len() != 0 {
				t.Fatalf("permission denial interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
			}
		})
	}
	nullField := strings.Replace(resultLine(clsessionfixture.UUID, "answer"), `,"session_id":`, `,"permission_denials":null,"session_id":`, 1)
	stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), nullField)
	var answer bytes.Buffer
	interp, err := NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != refusalMalformed || answer.Len() != 0 {
		t.Fatalf("null permission denials interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
}

func TestDuplicateMalformedOversizedAndConflictingResultsReject(t *testing.T) {
	cases := []struct {
		name   string
		stdout []byte
	}{
		{name: "duplicate result", stdout: clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), resultLine(clsessionfixture.UUID, "first"), resultLine(clsessionfixture.UUID, "second"))},
		{name: "conflicting session", stdout: clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), resultLine("123e4567-e89b-12d3-a456-426614174001", "answer"))},
		{name: "duplicate key", stdout: clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), `{"type":"result","subtype":"success","is_error":false,"is_error":false,"result":"answer","session_id":"`+clsessionfixture.UUID+`"}`)},
		{name: "truncated", stdout: append(clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), resultLine(clsessionfixture.UUID, "answer")), []byte("\n{\"type\":\"system\"")...)},
		{name: "invalid utf8", stdout: append(clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), resultLine(clsessionfixture.UUID, "answer")), []byte("\n\xff")...)},
		{name: "oversized", stdout: append(clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), resultLine(clsessionfixture.UUID, "answer")), append([]byte("\n{"), bytes.Repeat([]byte{'x'}, controlrecord.MaxControlRecordSize)...)...)},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var answer bytes.Buffer
			interp, err := NewInterpreter().Evaluate(claudeContinuationInput(testCase.stdout, clsessionfixture.UUID), &clevidence.Evidence{Stdout: testCase.stdout}, &answer)
			if err != nil || interp.Verdict != task.VerdictRejected || answer.Len() != 0 {
				t.Fatalf("interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
			}
		})
	}
}

func TestSealFailuresTakePrecedenceAfterEvidenceDrain(t *testing.T) {
	stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), resultLine(clsessionfixture.UUID, "answer"))
	for _, alter := range []func(*exitrecord.ProviderExitRecord){
		func(seal *exitrecord.ProviderExitRecord) { seal.ExitCode = 7 },
		func(seal *exitrecord.ProviderExitRecord) { seal.Error = "capture failed" },
		func(seal *exitrecord.ProviderExitRecord) {
			seal.InvocationState = exitrecord.InvocationStartFailed
			seal.Error = "start failed"
		},
	} {
		seal := claudeTestSeal(stdout)
		alter(&seal)
		var answer bytes.Buffer
		interp, err := NewInterpreter().Evaluate(predicate.Input{Seal: seal, ExpectedSession: tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}}, &clevidence.Evidence{Stdout: stdout, Stderr: []byte("diagnostic")}, &answer)
		if err != nil || interp.Verdict != task.VerdictRejected || !strings.HasPrefix(interp.Refusal, refusalProviderFailed) || answer.Len() != 0 {
			t.Fatalf("interpretation=%+v err=%v", interp, err)
		}
	}
}

func TestIdentityMismatchRejectsWithoutWritingAnswer(t *testing.T) {
	fresh, err := clidentity.FreshSessionID(clsessionfixture.RootID, clsessionfixture.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(fresh), resultLine(fresh, "answer"))
	for _, input := range []predicate.Input{
		{Seal: claudeTestSeal(stdout), ExpectedSession: tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}},
		{Seal: claudeTestSeal(stdout), ExpectedSession: tasksession.SessionExpectation{}, RecordedSession: &tasksession.SessionIdentity{Provider: clcontract.Provider, ConversationID: clsessionfixture.UUID}},
		{Seal: claudeTestSeal(stdout), ExpectedSession: tasksession.SessionExpectation{}, RecordedSession: &tasksession.SessionIdentity{Provider: "other:provider", ConversationID: fresh}},
	} {
		var answer bytes.Buffer
		interp, err := NewInterpreter().Evaluate(input, &clevidence.Evidence{Stdout: stdout}, &answer)
		if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != refusalIdentity || answer.Len() != 0 {
			t.Fatalf("interpretation=%+v err=%v", interp, err)
		}
	}
}

func TestReaderAndWriterFailuresRemainOperationalErrors(t *testing.T) {
	stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), resultLine(clsessionfixture.UUID, strings.Repeat("a", clcontract.AnswerChunkBytes+10)))
	readErr := errors.New("stdout read failed")
	interp, err := NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{StdoutReader: &claudeErrorReader{data: stdout, err: readErr}}, &bytes.Buffer{})
	if !errors.Is(err, readErr) || interp.Verdict != "" {
		t.Fatalf("interpretation=%+v err=%v", interp, err)
	}

	writerErr := errors.New("answer write failed")
	var answer claudeFailingWriter
	answer.err = writerErr
	interp, err = NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{Stdout: stdout}, &answer)
	if !errors.Is(err, writerErr) || interp.Verdict != "" {
		t.Fatalf("interpretation=%+v err=%v", interp, err)
	}
	short := &claudeShortWriter{remaining: 37}
	interp, err = NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{Stdout: stdout}, short)
	if !errors.Is(err, io.ErrShortWrite) || interp.Verdict != "" || short.Len() != 37 {
		t.Fatalf("short writer interpretation=%+v bytes=%d err=%v", interp, short.Len(), err)
	}
}

func TestSemanticFaultStillDrainsBothStreams(t *testing.T) {
	stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), resultLine(clsessionfixture.UUID, "answer"), `{"type":"turn.stopped"}`)
	stdoutReader := &claudeTrackingReader{data: stdout, chunk: 3}
	stderrReader := &claudeTrackingReader{data: []byte("diagnostic"), chunk: 2}
	interp, err := NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{StdoutReader: stdoutReader, StderrReader: stderrReader}, &bytes.Buffer{})
	if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != refusalMalformed {
		t.Fatalf("interpretation=%+v err=%v", interp, err)
	}
	if stdoutReader.off != len(stdout) || !stdoutReader.eof || stderrReader.off != len("diagnostic") || !stderrReader.eof {
		t.Fatalf("streams not drained: stdout=%+v stderr=%+v", stdoutReader, stderrReader)
	}
}

func TestUsagePreservesNullsAndRejectsNegativeCounters(t *testing.T) {
	stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), `{"type":"result","subtype":"success","is_error":false,"result":"answer","session_id":"`+clsessionfixture.UUID+`","usage":{"input_tokens":null,"output_tokens":2,"cache_read_input_tokens":null},"modelUsage":{"claude-test":{"inputTokens":null,"outputTokens":2,"costUSD":null}}}`)
	var answer bytes.Buffer
	interp, err := NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || interp.Verdict != task.VerdictCommitted || len(interp.Usage) != 1 {
		t.Fatalf("interpretation=%+v err=%v", interp, err)
	}
	if len(interp.Diagnostics) != 1 || interp.Diagnostics[0].Code != "optional_usage_unavailable" || strings.Contains(interp.Diagnostics[0].Message, "input_tokens") {
		t.Fatalf("unreliable usage warning=%+v", interp.Diagnostics)
	}
	if interp.Usage[0].InputTokens != nil || interp.Usage[0].CacheReadTokens != nil || interp.Usage[0].TotalTokens != nil {
		t.Fatalf("null usage became available: %+v", interp.Usage[0])
	}
	assertClaudeInt64(t, "output", interp.Usage[0].OutputTokens, 2)
	negative := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), `{"type":"result","subtype":"success","is_error":false,"result":"answer","session_id":"`+clsessionfixture.UUID+`","usage":{"output_tokens":-1}}`)
	interp, err = NewInterpreter().Evaluate(claudeContinuationInput(negative, clsessionfixture.UUID), &clevidence.Evidence{Stdout: negative}, &bytes.Buffer{})
	if err != nil || interp.Verdict != task.VerdictCommitted {
		t.Fatalf("negative usage interpretation=%+v err=%v", interp, err)
	}
	historicalInput := claudeContinuationInput(negative, clsessionfixture.UUID)
	historicalInput.Seal.Predicate = clcontract.HistoricalNativeReferenceForMode(clcontract.Mode)
	interp, err = newHistoricalNativeInterpreter(clcontract.Mode).Evaluate(historicalInput, &clevidence.Evidence{Stdout: negative}, &bytes.Buffer{})
	if err != nil || interp.Verdict != task.VerdictRejected || len(interp.Diagnostics) != 0 {
		t.Fatalf("historical negative usage interpretation=%+v err=%v", interp, err)
	}
}

func TestManyLargeAssistantEventsDoNotBecomeParserState(t *testing.T) {
	var stream strings.Builder
	stream.WriteString(clstreamfixture.InitLine(clsessionfixture.UUID))
	large := strings.Repeat("draft", 1500)
	for index := 0; index < 256; index++ {
		if _, err := fmt.Fprintf(&stream, "\n{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":%q}]},\"session_id\":%q}", large, clsessionfixture.UUID); err != nil {
			t.Fatal(err)
		}
	}
	stream.WriteByte('\n')
	stream.WriteString(resultLine(clsessionfixture.UUID, "final"))
	state, err := parseStdout(strings.NewReader(stream.String()))
	if err != nil || state.semanticFault() || !state.resultSeen || !state.result.CurrentAnswerSet || state.result.CurrentAnswer.Len() != int64(len("final")) {
		t.Fatalf("state=%+v err=%v", state, err)
	}
	if len(state.result.Answer) != 0 || len(state.init.tools) != 3 {
		t.Fatalf("parser retained unexpected answer/init state: %+v", state)
	}
}

func TestCurrentInterpreterSkipsLargeOpaqueToolInputAndDuplicateMetadata(t *testing.T) {
	opaque := strings.Repeat("x", controlrecord.MaxControlRecordSize+4096)
	assistant := fmt.Sprintf(`{"type":"assistant","session_id":%q,"message":{"role":"assistant","content":[{"type":"tool_use","id":"tool-1","name":"provider-tool","input":{"opaque":%q,"metadata":{"same":1,"other":2}}}]},"metadata":{"same":1,"other":2}}`, clsessionfixture.UUID, opaque)
	stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), assistant, resultLine(clsessionfixture.UUID, "small answer"))
	var answer bytes.Buffer
	interpretation, err := NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || interpretation.Verdict != task.VerdictCommitted || answer.String() != "small answer" {
		t.Fatalf("interpretation=%+v answer=%q err=%v", interpretation, answer.String(), err)
	}
}

// TestScopedInterpreterRejectsDuplicateUnknownNestedKeys pins the frozen
// whole-record key check; the current revision's opaque payload rule is in
// advisory_test.go.
func TestScopedInterpreterRejectsDuplicateUnknownNestedKeys(t *testing.T) {
	assistant := fmt.Sprintf(`{"type":"assistant","session_id":%q,"message":{"role":"assistant","content":[{"type":"tool_use","id":"tool-1","name":"provider-tool","input":{"metadata":{"same":1,"SAME":2}}}]}}`, clsessionfixture.UUID)
	stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), assistant, resultLine(clsessionfixture.UUID, "answer"))
	interpretation, err := newScopedInterpreter(clcontract.Mode).Evaluate(clevidence.Input(stdout, clcontract.ScopedReference(clcontract.Mode)), &clevidence.Evidence{Stdout: stdout}, io.Discard)
	if err != nil || interpretation.Verdict != task.VerdictRejected || interpretation.Refusal != refusalMalformed {
		t.Fatalf("duplicate nested key interpretation=%+v err=%v", interpretation, err)
	}
}

// TestScopedToolInventoryIsBounded pins the frozen init inventory bound; the
// current revision never retains the advisory inventory.
func TestScopedToolInventoryIsBounded(t *testing.T) {
	var tools strings.Builder
	for index := 0; index <= clcontract.MaxCurrentToolCount; index++ {
		if index > 0 {
			tools.WriteByte(',')
		}
		fmt.Fprintf(&tools, "%q", fmt.Sprintf("provider-tool-%d", index))
	}
	init := strings.Replace(clstreamfixture.InitLine(clsessionfixture.UUID), `"tools":["Read","Glob","Grep"]`, `"tools":[`+tools.String()+`]`, 1)
	stdout := clstreamfixture.JSONL(init, resultLine(clsessionfixture.UUID, "answer"))
	interpretation, err := newScopedInterpreter(clcontract.Mode).Evaluate(clevidence.Input(stdout, clcontract.ScopedReference(clcontract.Mode)), &clevidence.Evidence{Stdout: stdout}, &bytes.Buffer{})
	if err != nil || interpretation.Verdict != task.VerdictRejected || interpretation.Refusal != refusalMalformed {
		t.Fatalf("unbounded tool inventory interpretation=%+v err=%v", interpretation, err)
	}
}

func TestCurrentInterpreterStreamsThirtyTwoMiBClaudeResult(t *testing.T) {
	answerText := strings.Repeat("a", 32<<20+1)
	stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), resultLine(clsessionfixture.UUID, answerText))
	var sink claudeCountingWriter
	interpretation, err := NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{Stdout: stdout}, &sink)
	if err != nil || interpretation.Verdict != task.VerdictCommitted || sink.count != len(answerText) || sink.max > 64<<10 {
		t.Fatalf("interpretation=%+v count=%d max=%d err=%v", interpretation, sink.count, sink.max, err)
	}
}

func TestCurrentDiagnosticDoesNotExposeProviderText(t *testing.T) {
	secret := "provider-secret-value"
	stdout := clstreamfixture.JSONL(clstreamfixture.InitLine(clsessionfixture.UUID), errorResultLine(clsessionfixture.UUID, clresult.ErrorDuringExecution, secret))
	var answer bytes.Buffer
	interpretation, err := NewInterpreter().Evaluate(claudeContinuationInput(stdout, clsessionfixture.UUID), &clevidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || interpretation.Verdict != task.VerdictRejected || len(interpretation.Diagnostics) == 0 || answer.Len() != 0 {
		t.Fatalf("interpretation=%+v answer=%q err=%v", interpretation, answer.String(), err)
	}
	for _, diagnostic := range interpretation.Diagnostics {
		if strings.Contains(diagnostic.Code, secret) || strings.Contains(diagnostic.Message, secret) {
			t.Fatalf("provider text leaked through diagnostic: %+v", diagnostic)
		}
	}
}

func resultLine(sessionID, answer string) string {
	encoded, err := json.Marshal(answer)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf(`{"type":"result","subtype":"success","is_error":false,"result":%s,"stop_reason":"end_turn","session_id":%q,"usage":{"input_tokens":12,"output_tokens":8,"cache_read_input_tokens":3,"cache_creation_input_tokens":2},"modelUsage":{"claude-test":{"inputTokens":12,"outputTokens":8,"costUSD":0.0012}},"total_cost_usd":0.0012,"duration_ms":1500,"num_turns":1}`, encoded, sessionID)
}

func errorResultLine(sessionID, subtype, diagnostic string) string {
	encoded, err := json.Marshal(diagnostic)
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf(`{"type":"result","subtype":%q,"is_error":true,"session_id":%q,"errors":[%s]}`, subtype, sessionID, encoded)
}

func resultLineWithErrors(result, entry string) string {
	return strings.Replace(result, `,"session_id":`, `,"errors":[`+entry+`],"session_id":`, 1)
}

func claudeInput(stdout []byte) predicate.Input {
	return predicate.Input{Seal: claudeTestSeal(stdout), ExpectedSession: tasksession.SessionExpectation{}}
}

func claudeContinuationInput(stdout []byte, sessionID string) predicate.Input {
	return predicate.Input{Seal: claudeTestSeal(stdout), ExpectedSession: tasksession.SessionExpectation{Required: true, ID: sessionID}}
}

func claudeTestSeal(stdout []byte) exitrecord.ProviderExitRecord {
	return clevidence.Seal(stdout, clcontract.Reference())
}

func assertClaudeInt64(t *testing.T, name string, got *int64, want int64) {
	t.Helper()
	if got == nil || *got != want {
		t.Fatalf("%s=%v want=%d", name, got, want)
	}
}

type claudeErrorReader struct {
	data []byte
	err  error
	off  int
}

func (r *claudeErrorReader) Read(p []byte) (int, error) {
	if r.off < len(r.data) {
		n := copy(p, r.data[r.off:])
		r.off += n
		return n, nil
	}
	return 0, r.err
}

func (r *claudeErrorReader) ReadAt(p []byte, offset int64) (int, error) {
	if offset < 0 || offset >= int64(len(r.data)) {
		return 0, r.err
	}
	n := copy(p, r.data[offset:])
	if n < len(p) {
		return n, r.err
	}
	return n, nil
}

type claudeTrackingReader struct {
	data  []byte
	chunk int
	off   int
	eof   bool
}

func (r *claudeTrackingReader) Read(p []byte) (int, error) {
	if r.off == len(r.data) {
		r.eof = true
		return 0, io.EOF
	}
	n := r.chunk
	if n <= 0 || n > len(p) {
		n = len(p)
	}
	if remaining := len(r.data) - r.off; n > remaining {
		n = remaining
	}
	copy(p[:n], r.data[r.off:r.off+n])
	r.off += n
	return n, nil
}

func (r *claudeTrackingReader) ReadAt(p []byte, offset int64) (int, error) {
	if offset < 0 || offset >= int64(len(r.data)) {
		return 0, io.EOF
	}
	n := copy(p, r.data[offset:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

type claudeFailingWriter struct{ err error }

func (w *claudeFailingWriter) Write([]byte) (int, error) { return 0, w.err }

type claudeShortWriter struct {
	bytes.Buffer
	remaining int
}

type claudeCountingWriter struct{ count, max int }

func (w *claudeCountingWriter) Write(data []byte) (int, error) {
	w.count += len(data)
	if len(data) > w.max {
		w.max = len(data)
	}
	return len(data), nil
}

func (w *claudeShortWriter) Write(data []byte) (int, error) {
	if w.remaining == 0 {
		return 0, nil
	}
	n := w.remaining
	if n > len(data) {
		n = len(data)
	}
	if _, err := w.Buffer.Write(data[:n]); err != nil {
		return 0, err
	}
	w.remaining -= n
	return n, nil
}
