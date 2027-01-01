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
	"github.com/hishamkaram/delegation-layer/internal/provider/pi/accounting"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pievidence "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/evidencefixture"
	pifixture "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

func piToolStream(sessionID, answer string) []byte {
	toolMessage := `{"role":"assistant","content":[{"type":"toolCall","id":"call-1","name":"read","arguments":{}}],"stopReason":"toolUse"}`
	finalMessage := fmt.Sprintf(`{"role":"assistant","content":[{"type":"text","text":%q}],"stopReason":"stop"}`, answer)
	return []byte(strings.Join([]string{
		pifixture.SessionLine(sessionID),
		`{"type":"agent_start"}`,
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, toolMessage),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[{}]}`, toolMessage),
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, finalMessage),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, finalMessage),
		fmt.Sprintf(`{"type":"agent_end","messages":[%s,%s]}`, toolMessage, finalMessage),
	}, "\n"))
}

func piWriteToolStream(sessionID, answer string) []byte {
	writeMessage := `{"role":"assistant","content":[{"type":"toolCall","id":"call-write","name":"write","arguments":{"path":"notes.txt","content":"fixture"}}],"stopReason":"toolUse"}`
	editMessage := `{"role":"assistant","content":[{"type":"toolCall","id":"call-edit","name":"edit","arguments":{"path":"notes.txt","oldText":"fixture","newText":"updated"}}],"stopReason":"toolUse"}`
	finalMessage := fmt.Sprintf(`{"role":"assistant","content":[{"type":"text","text":%q}],"stopReason":"stop"}`, answer)
	return []byte(strings.Join([]string{
		pifixture.SessionLine(sessionID),
		`{"type":"agent_start"}`,
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, writeMessage),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[{}]}`, writeMessage),
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, editMessage),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[{}]}`, editMessage),
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, finalMessage),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, finalMessage),
		fmt.Sprintf(`{"type":"agent_end","messages":[%s,%s,%s]}`, writeMessage, editMessage, finalMessage),
	}, "\n"))
}

func piNativeRetryStream(sessionID, answer string, settled bool) []byte {
	failedMessage := `{"role":"assistant","content":[{"type":"thinking"}],"stopReason":"error","errorMessage":"retryable provider error"}`
	toolMessage := `{"role":"assistant","content":[{"type":"toolCall","id":"call-retry","name":"read","arguments":{}}],"stopReason":"toolUse"}`
	finalMessage := fmt.Sprintf(`{"role":"assistant","content":[{"type":"thinking"},{"type":"text","text":%q}],"stopReason":"stop"}`, answer)
	lines := []string{
		pifixture.SessionLine(sessionID),
		`{"type":"agent_start"}`,
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, failedMessage),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, failedMessage),
		fmt.Sprintf(`{"type":"agent_end","willRetry":true,"messages":[%s]}`, failedMessage),
		`{"type":"auto_retry_start","attempt":1,"maxAttempts":3,"delayMs":2000,"errorMessage":"retryable provider error"}`,
		`{"type":"agent_start"}`,
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, toolMessage),
		`{"type":"auto_retry_end","attempt":1,"success":true}`,
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[{}]}`, toolMessage),
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, finalMessage),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, finalMessage),
		fmt.Sprintf(`{"type":"agent_end","willRetry":false,"messages":[%s,%s]}`, toolMessage, finalMessage),
	}
	if settled {
		lines = append(lines, `{"type":"agent_settled"}`)
	}
	return []byte(strings.Join(lines, "\n"))
}

func piNativeRetryExhaustionStream(sessionID string, settled bool) []byte {
	failedMessage := `{"role":"assistant","content":[{"type":"thinking"}],"stopReason":"error","errorMessage":"retryable provider error"}`
	lines := []string{pifixture.SessionLine(sessionID)}
	for attempt := 0; attempt < 3; attempt++ {
		lines = append(lines,
			`{"type":"agent_start"}`,
			`{"type":"turn_start"}`,
			`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
			fmt.Sprintf(`{"type":"message_end","message":%s}`, failedMessage),
			fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, failedMessage),
		)
		willRetry := "true"
		if attempt == 2 {
			willRetry = "false"
		}
		lines = append(lines, fmt.Sprintf(`{"type":"agent_end","willRetry":%s,"messages":[%s]}`, willRetry, failedMessage))
		if attempt < 2 {
			lines = append(lines, fmt.Sprintf(`{"type":"auto_retry_start","attempt":%d,"maxAttempts":3,"delayMs":2000}`, attempt+1))
		}
	}
	lines = append(lines, `{"type":"auto_retry_end","attempt":2,"success":false}`)
	if settled {
		lines = append(lines, `{"type":"agent_settled"}`)
	}
	return []byte(strings.Join(lines, "\n"))
}

func piSequentialSuccessfulCyclesStream(sessionID, first, second string) []byte {
	firstStream := pievidence.Stream(sessionID, first, true)
	secondStream := pievidence.Stream(sessionID, second, true)
	secondLines := strings.Split(string(secondStream), "\n")[1:]
	return []byte(string(firstStream) + "\n" + strings.Join(secondLines, "\n"))
}

func TestPiInterpreterCommitsValidatedJSONStream(t *testing.T) {
	stdout := pievidence.Stream(pifixture.UUID, "answer from Pi", true)
	ref := picontract.ReferenceForMode(picontract.ModeReadOnly)
	seal := pievidence.Seal(ref, stdout, nil)
	var out bytes.Buffer
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(predicate.Input{Seal: seal}, pievidence.Evidence{Stdout: stdout}, &out)
	if err != nil {
		t.Fatal(err)
	}
	if result.Verdict != task.VerdictCommitted || result.Refusal != "" || out.String() != "answer from Pi" {
		t.Fatalf("result=%+v output=%q", result, out.String())
	}
	if result.Session == nil || result.Session.Provider != picontract.Provider || result.Session.ConversationID != pifixture.UUID {
		t.Fatalf("session=%+v", result.Session)
	}
	if len(result.Usage) != 1 || result.Usage[0].Scope != taskusage.UsageScopeUnknown || result.Usage[0].InputTokens == nil || *result.Usage[0].InputTokens != 3 {
		t.Fatalf("usage=%+v", result.Usage)
	}
}

func TestCurrentPiInterpreterWarnsOnUnreliableUsage(t *testing.T) {
	stdout := bytes.Replace(pievidence.Stream(pifixture.UUID, "answer from Pi", true), []byte(`"output_tokens":2`), []byte(`"output_tokens":-1`), 1)
	var out bytes.Buffer
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(predicate.Input{Seal: pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, &out)
	if err != nil || result.Verdict != task.VerdictCommitted || out.String() != "answer from Pi" {
		t.Fatalf("result=%+v output=%q err=%v", result, out.String(), err)
	}
	if len(result.Diagnostics) != 1 || result.Diagnostics[0].Code != "optional_usage_unavailable" || strings.Contains(result.Diagnostics[0].Message, "output_tokens") {
		t.Fatalf("usage diagnostics=%+v", result.Diagnostics)
	}
	if len(result.Usage) != 1 || result.Usage[0].Reliability != taskusage.UsageReliabilityUnreliable || result.Usage[0].OutputTokens != nil {
		t.Fatalf("unreliable usage=%+v", result.Usage)
	}
}

func TestCurrentPiDiagnosticDoesNotExposeProviderText(t *testing.T) {
	secret := "provider-secret-value"
	stdout := append(pievidence.Stream(pifixture.UUID, "answer", true), []byte(fmt.Sprintf("\n{\"type\":\"error\",\"error\":{\"message\":%q}}", secret))...)
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(predicate.Input{Seal: pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, io.Discard)
	if err != nil || result.Verdict != task.VerdictRejected || len(result.Diagnostics) == 0 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	for _, diagnostic := range result.Diagnostics {
		if strings.Contains(diagnostic.Code, secret) || strings.Contains(diagnostic.Message, secret) {
			t.Fatalf("provider text leaked through diagnostic: %+v", diagnostic)
		}
	}
}

func TestCurrentPiInterpreterReportsNonzeroProviderExit(t *testing.T) {
	stdout := pievidence.Stream(pifixture.UUID, "untrusted answer", true)
	seal := pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)
	seal.ExitCode = 1
	var answer bytes.Buffer
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(predicate.Input{Seal: seal}, pievidence.Evidence{Stdout: stdout}, &answer)
	if err != nil {
		t.Fatal(err)
	}
	if result.Verdict != task.VerdictRejected || result.Refusal != "provider-failed: exit_code=1" || answer.Len() != 0 {
		t.Fatalf("result=%+v answer=%q", result, answer.String())
	}
	if len(result.Diagnostics) != 1 || result.Diagnostics[0].Code != "provider_failed" || result.Diagnostics[0].Message != "Pi reported a failed or interrupted completion." {
		t.Fatalf("diagnostics=%+v", result.Diagnostics)
	}
}

func TestRecordFaultDoesNotBlamePi(t *testing.T) {
	stdout := pievidence.Stream(pifixture.UUID, "answer", true)
	seal := pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)
	seal.Error = "interactive protocol did not complete: delegate could not use its interaction record: lock acquisition busy"
	var answer bytes.Buffer
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(predicate.Input{Seal: seal}, pievidence.Evidence{Stdout: stdout}, &answer)
	if err != nil {
		t.Fatal(err)
	}
	if result.Verdict != task.VerdictRejected || result.Refusal != "provider-failed: seal_error: "+seal.Error || answer.Len() != 0 || len(result.Diagnostics) == 0 || result.Diagnostics[0].Code != "interaction_record_failed" {
		t.Fatalf("result=%+v answer=%q", result, answer.String())
	}
}

func TestCurrentInterpreterSkipsLargeOpaqueToolArguments(t *testing.T) {
	opaque := strings.Repeat("x", controlrecord.MaxControlRecordSize+4096)
	toolMessage := fmt.Sprintf(`{"role":"assistant","content":[{"type":"toolCall","id":"call-large","name":"read","text":1,"text":2,"arguments":{"opaque":%q,"metadata":{"same":1,"same":2}}}],"stopReason":"toolUse"}`, opaque)
	finalMessage := `{"role":"assistant","content":[{"type":"text","text":"small answer"}],"stopReason":"stop"}`
	stdout := []byte(strings.Join([]string{
		pifixture.SessionLine(pifixture.UUID), `{"type":"agent_start"}`, `{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, toolMessage),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[{}]}`, toolMessage),
		`{"type":"turn_start"}`, `{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, finalMessage),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, finalMessage),
		fmt.Sprintf(`{"type":"agent_end","messages":[%s,%s]}`, toolMessage, finalMessage),
	}, "\n"))
	var answer bytes.Buffer
	interpretation, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(predicate.Input{Seal: pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || interpretation.Verdict != task.VerdictCommitted || answer.String() != "small answer" {
		t.Fatalf("interpretation=%+v answer=%q err=%v", interpretation, answer.String(), err)
	}
}

func TestCurrentInterpreterStreamsThirtyTwoMiBPiAnswer(t *testing.T) {
	answerText := strings.Repeat("a", (32<<20)+1)
	stdout := pievidence.Stream(pifixture.UUID, answerText, true)
	var sink piCountingWriter
	interpretation, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(predicate.Input{Seal: pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, &sink)
	if err != nil || interpretation.Verdict != task.VerdictCommitted || sink.count != len(answerText) || sink.max > 64<<10 {
		t.Fatalf("interpretation=%+v count=%d max=%d err=%v", interpretation, sink.count, sink.max, err)
	}
}

func TestCurrentInterpreterStreamsFragmentedPiAnswer(t *testing.T) {
	const fragments = 2048
	message := fragmentedPiMessage(fragments)
	stdout := []byte(strings.Join([]string{
		pifixture.SessionLine(pifixture.UUID),
		`{"type":"agent_start"}`,
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, message),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, message),
		fmt.Sprintf(`{"type":"agent_end","messages":[%s]}`, message),
	}, "\n"))
	var answer bytes.Buffer
	interpretation, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(
		predicate.Input{Seal: pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)},
		pievidence.Evidence{Stdout: stdout}, &answer,
	)
	if err != nil || interpretation.Verdict != task.VerdictCommitted || answer.String() != strings.Repeat("x", fragments) {
		t.Fatalf("interpretation=%+v answer length=%d err=%v", interpretation, answer.Len(), err)
	}
}

func TestCurrentInterpreterRejectsDuplicateAnswerText(t *testing.T) {
	stdout := bytes.ReplaceAll(pievidence.Stream(pifixture.UUID, "answer", true), []byte(`"text":"answer"`), []byte(`"text":"answer","text":"different"`))
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(predicate.Input{Seal: pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, io.Discard)
	if err != nil || result.Verdict != task.VerdictRejected || len(result.Diagnostics) == 0 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if result.Diagnostics[0].Event != 0 {
		t.Fatalf("diagnostic invented an event position: %+v", result.Diagnostics[0])
	}
}

func fragmentedPiMessage(fragments int) string {
	var message strings.Builder
	message.WriteString(`{"role":"assistant","content":[`)
	for i := 0; i < fragments; i++ {
		if i > 0 {
			message.WriteByte(',')
		}
		message.WriteString(`{"type":"text","text":"x"}`)
	}
	message.WriteString(`],"stopReason":"stop"}`)
	return message.String()
}

func TestCurrentInterpreterRecoversImmediatelyPreviousContractWithoutChangingSeal(t *testing.T) {
	for _, fixture := range []struct {
		mode       string
		historical predicate.Interpreter
	}{
		{mode: picontract.ModeReadOnly, historical: NewHistoricalV5Interpreter(picontract.ModeReadOnly)},
		{mode: picontract.ModeWorkspaceWrite, historical: NewHistoricalV7Interpreter(picontract.ModeWorkspaceWrite)},
	} {
		t.Run(fixture.mode, func(t *testing.T) {
			stdout := pievidence.Stream(pifixture.UUID, "recovered", true)
			historical := fixture.historical
			seal := pievidence.Seal(historical.Reference(), stdout, nil)
			input := predicate.Input{Seal: seal}
			current := NewInterpreter(fixture.mode)
			recoverable, ok := current.(interface {
				Target() predicateref.PredicateRef
				CanRecover(predicateref.PredicateRef) bool
				Recover(predicate.Input, predicate.Evidence, io.Writer) (taskinterpretation.Interpretation, error)
			})
			if !ok || !recoverable.CanRecover(historical.Reference()) || recoverable.CanRecover(current.Reference()) {
				t.Fatal("current Pi interpreter recovery mapping is incorrect")
			}
			var answer bytes.Buffer
			interpretation, err := recoverable.Recover(input, pievidence.Evidence{Stdout: stdout}, &answer)
			if err != nil || interpretation.Verdict != task.VerdictCommitted || answer.String() != "recovered" || !input.Seal.Predicate.Equal(historical.Reference()) {
				t.Fatalf("recovery interpretation=%+v answer=%q err=%v seal=%+v", interpretation, answer.String(), err, input.Seal.Predicate)
			}
		})
	}
}

func TestPiInterpreterAcceptsNativeSettledCompletion(t *testing.T) {
	// Pi JSON mode emits agent_settled immediately after agent_end for a
	// successful noninteractive invocation. It is a terminal lifecycle marker;
	// the validated answer still comes from turn_end and agent_end.
	stdout := append(pievidence.Stream(pifixture.UUID, "settled answer", true), []byte("\n{\"type\":\"agent_settled\"}")...)
	seal := pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)
	var out bytes.Buffer
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(predicate.Input{Seal: seal}, pievidence.Evidence{Stdout: stdout}, &out)
	if err != nil || result.Verdict != task.VerdictCommitted || out.String() != "settled answer" {
		t.Fatalf("result=%+v err=%v output=%q", result, err, out.String())
	}
}

func TestPiInterpreterAcceptsMultipleToolTurns(t *testing.T) {
	stdout := piToolStream(pifixture.UUID, "final after tool")
	ref := picontract.ReferenceForMode(picontract.ModeReadOnly)
	seal := pievidence.Seal(ref, stdout, nil)
	var out bytes.Buffer
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(predicate.Input{Seal: seal}, pievidence.Evidence{Stdout: stdout}, &out)
	if err != nil || result.Verdict != task.VerdictCommitted || out.String() != "final after tool" {
		t.Fatalf("result=%+v err=%v output=%q", result, err, out.String())
	}
}

func TestPiWorkspaceWriteInterpreterAcceptsMultipleNativeToolTurns(t *testing.T) {
	stdout := piWriteToolStream(pifixture.UUID, "final after writes")
	ref := picontract.ReferenceForMode(picontract.ModeWorkspaceWrite)
	seal := pievidence.Seal(ref, stdout, nil)
	var out bytes.Buffer
	result, err := NewInterpreter(picontract.ModeWorkspaceWrite).Evaluate(predicate.Input{Seal: seal}, pievidence.Evidence{Stdout: stdout}, &out)
	if err != nil || result.Verdict != task.VerdictCommitted || out.String() != "final after writes" {
		t.Fatalf("result=%+v err=%v output=%q", result, err, out.String())
	}
}

func TestPiWorkspaceWriteInterpreterRejectsReadOnlyPredicate(t *testing.T) {
	stdout := piWriteToolStream(pifixture.UUID, "final after writes")
	_, err := NewInterpreter(picontract.ModeWorkspaceWrite).Evaluate(
		predicate.Input{Seal: pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, io.Discard,
	)
	if !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("wrong predicate error=%v", err)
	}
}

func TestPiInterpreterAcceptsDocumentedNativeRetryCycle(t *testing.T) {
	for _, mode := range []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} {
		t.Run(mode, func(t *testing.T) {
			stdout := piNativeRetryStream(pifixture.UUID, "final after native retry", true)
			seal := pievidence.Seal(picontract.ReferenceForMode(mode), stdout, nil)
			var out bytes.Buffer
			result, err := NewInterpreter(mode).Evaluate(predicate.Input{Seal: seal}, pievidence.Evidence{Stdout: stdout}, &out)
			if err != nil || result.Verdict != task.VerdictCommitted || out.String() != "final after native retry" {
				t.Fatalf("result=%+v err=%v output=%q", result, err, out.String())
			}
		})
	}
}

func TestPiInterpreterAcceptsNativeRetryAtSealedEOF(t *testing.T) {
	stdout := piNativeRetryStream(pifixture.UUID, "final at EOF", false)
	var out bytes.Buffer
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(
		predicate.Input{Seal: pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, &out,
	)
	if err != nil || result.Verdict != task.VerdictCommitted || out.String() != "final at EOF" {
		t.Fatalf("result=%+v err=%v output=%q", result, err, out.String())
	}
}

func TestPiInterpreterAcceptsHistoricalRetryEndAfterCompleteCycle(t *testing.T) {
	for _, mode := range []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} {
		t.Run(mode, func(t *testing.T) {
			stdout := append(piNativeRetryStream(pifixture.UUID, "completed retry", false), []byte("\n{\"type\":\"auto_retry_end\",\"success\":true}")...)
			var out bytes.Buffer
			interpreter := NewHistoricalV3Interpreter(mode)
			result, err := interpreter.Evaluate(predicate.Input{Seal: pievidence.Seal(interpreter.Reference(), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, &out)
			if err != nil || result.Verdict != task.VerdictCommitted || out.String() != "completed retry" {
				t.Fatalf("result=%+v err=%v output=%q", result, err, out.String())
			}
		})
	}
}

func TestPiInterpreterRejectsCurrentRetryEndAfterCompleteCycle(t *testing.T) {
	for _, mode := range []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} {
		t.Run(mode, func(t *testing.T) {
			stdout := append(piNativeRetryStream(pifixture.UUID, "completed retry", false), []byte("\n{\"type\":\"auto_retry_end\",\"success\":true}")...)
			var out bytes.Buffer
			result, err := NewInterpreter(mode).Evaluate(
				predicate.Input{Seal: pievidence.Seal(picontract.ReferenceForMode(mode), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, &out,
			)
			if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != refusalMalformed || out.Len() != 0 {
				t.Fatalf("result=%+v err=%v output=%q", result, err, out.String())
			}
		})
	}
}

func TestPiInterpreterRejectsConflictingFailedCycleErrorMessageBeforeRetry(t *testing.T) {
	lines := strings.Split(string(piNativeRetryStream(pifixture.UUID, "recovered", false)), "\n")
	for index, line := range lines {
		if strings.Contains(line, `"type":"agent_end","willRetry":true`) {
			lines[index] = strings.Replace(line, `"errorMessage":"retryable provider error"`, `"errorMessage":"different provider error"`, 1)
			break
		}
	}
	stdout := []byte(strings.Join(lines, "\n"))
	var out bytes.Buffer
	result, err := NewInterpreter(picontract.ModeWorkspaceWrite).Evaluate(
		predicate.Input{Seal: pievidence.Seal(picontract.ReferenceForMode(picontract.ModeWorkspaceWrite), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, &out,
	)
	if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != refusalMalformed || out.Len() != 0 {
		t.Fatalf("result=%+v err=%v output=%q", result, err, out.String())
	}
}

func TestPiHistoricalV3AcceptsConflictingFailedCycleErrorMessage(t *testing.T) {
	lines := strings.Split(string(piNativeRetryStream(pifixture.UUID, "recovered", false)), "\n")
	for index, line := range lines {
		if strings.Contains(line, `"type":"turn_end"`) && strings.Contains(line, `"errorMessage":"retryable provider error"`) {
			lines[index] = strings.Replace(line, `"errorMessage":"retryable provider error"`, `"errorMessage":"different provider error"`, 1)
			break
		}
	}
	stdout := []byte(strings.Join(lines, "\n"))
	interpreter := NewHistoricalV3Interpreter(picontract.ModeReadOnly)
	var out bytes.Buffer
	result, err := interpreter.Evaluate(
		predicate.Input{Seal: pievidence.Seal(interpreter.Reference(), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, &out,
	)
	if err != nil || result.Verdict != task.VerdictCommitted || out.String() != "recovered" {
		t.Fatalf("result=%+v err=%v output=%q", result, err, out.String())
	}
}

func TestPiInterpreterRejectsConflictingFailedCycleBeforeRetry(t *testing.T) {
	for _, reason := range []string{"error", "length", "aborted"} {
		for _, field := range []string{"text", "stop reason"} {
			t.Run(reason+"/"+field, func(t *testing.T) {
				first := strings.ReplaceAll(string(pievidence.Stream(pifixture.UUID, "partial", true)), `"stopReason":"stop"`, fmt.Sprintf(`"stopReason":%q`, reason))
				lines := strings.Split(first, "\n")
				last := len(lines) - 1
				if field == "text" {
					lines[last] = strings.Replace(lines[last], `"text":"partial"`, `"text":"conflicting"`, 1)
				} else {
					other := "error"
					if reason == other {
						other = "length"
					}
					lines[last] = strings.Replace(lines[last], fmt.Sprintf(`"stopReason":%q`, reason), fmt.Sprintf(`"stopReason":%q`, other), 1)
				}
				lines = append(lines, `{"type":"auto_retry_start"}`)
				lines = append(lines, strings.Split(string(pievidence.Stream(pifixture.UUID, "recovered", true)), "\n")[1:]...)
				stdout := []byte(strings.Join(lines, "\n"))
				var out bytes.Buffer
				result, err := NewInterpreter(picontract.ModeWorkspaceWrite).Evaluate(
					predicate.Input{Seal: pievidence.Seal(picontract.ReferenceForMode(picontract.ModeWorkspaceWrite), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, &out,
				)
				if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != refusalMalformed || out.Len() != 0 {
					t.Fatalf("result=%+v err=%v output=%q", result, err, out.String())
				}
			})
		}
	}
}

func TestPiInterpreterRequiresAgentSettledToBeTerminal(t *testing.T) {
	stdout := append(piNativeRetryStream(pifixture.UUID, "settled final", true), []byte("\n{\"type\":\"telemetry\"}")...)
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(
		predicate.Input{Seal: pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, io.Discard,
	)
	if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != refusalMalformed {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

func TestPiInterpreterRejectsInvalidNativeCycleLifecycle(t *testing.T) {
	valid := piNativeRetryStream(pifixture.UUID, "final after native retry", true)
	overlappingStart := []byte(strings.Replace(string(valid),
		`{"type":"turn_start"}`,
		`{"type":"agent_start"}`+"\n"+`{"type":"turn_start"}`, 1))
	lines := strings.Split(string(valid), "\n")
	truncated := []byte(strings.Join(lines[:len(lines)-2], "\n"))
	trailingRetry := append(append([]byte{}, pievidence.Stream(pifixture.UUID, "complete before trailing retry", true)...), []byte("\n{\"type\":\"auto_retry_start\",\"attempt\":99}")...)
	cases := []struct {
		name    string
		stdout  []byte
		refusal string
	}{
		{name: "overlapping retry start", stdout: overlappingStart, refusal: refusalMalformed},
		{name: "truncated final cycle", stdout: truncated, refusal: refusalIncomplete},
		{name: "trailing retry start", stdout: trailingRetry, refusal: refusalIncomplete},
		{name: "retry end without a subsequent cycle", stdout: append(append([]byte{}, trailingRetry...), []byte("\n{\"type\":\"auto_retry_end\",\"success\":false}")...), refusal: refusalIncomplete},
		{name: "retry end before active cycle", stdout: append([]byte(`{"type":"auto_retry_end","success":true}`+"\n"), pievidence.Stream(pifixture.UUID, "later cycle", true)...), refusal: refusalMalformed},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			seal := pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), testCase.stdout, nil)
			result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(predicate.Input{Seal: seal}, pievidence.Evidence{Stdout: testCase.stdout}, io.Discard)
			if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != testCase.refusal {
				t.Fatalf("result=%+v err=%v want refusal=%q", result, err, testCase.refusal)
			}
		})
	}
}

func TestPiInterpreterAcceptsSequentialCompleteNativeCycles(t *testing.T) {
	stdout := piSequentialSuccessfulCyclesStream(pifixture.UUID, "compaction result", "final followup")
	var out bytes.Buffer
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(
		predicate.Input{Seal: pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, &out,
	)
	if err != nil || result.Verdict != task.VerdictCommitted || out.String() != "final followup" {
		t.Fatalf("result=%+v err=%v output=%q", result, err, out.String())
	}
}

func TestPiInterpreterAcceptsMultipleFailedNativeCyclesBeforeSuccess(t *testing.T) {
	failed := `{"role":"assistant","content":[{"type":"thinking"}],"stopReason":"error","errorMessage":"retryable provider error"}`
	success := `{"role":"assistant","content":[{"type":"text","text":"recovered"}],"stopReason":"stop"}`
	lines := []string{
		pifixture.SessionLine(pifixture.UUID),
		`{"type":"agent_start"}`,
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, failed),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, failed),
		fmt.Sprintf(`{"type":"agent_end","messages":[%s]}`, failed),
		`{"type":"auto_retry_start","attempt":1}`,
		`{"type":"agent_start"}`,
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, failed),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, failed),
		fmt.Sprintf(`{"type":"agent_end","willRetry":true,"messages":[%s]}`, failed),
		`{"type":"auto_retry_start","attempt":2,"maxAttempts":"provider-owned"}`,
		`{"type":"agent_start"}`,
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, success),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, success),
		fmt.Sprintf(`{"type":"agent_end","willRetry":false,"messages":[%s]}`, success),
	}
	stdout := []byte(strings.Join(lines, "\n"))
	var out bytes.Buffer
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(
		predicate.Input{Seal: pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, &out,
	)
	if err != nil || result.Verdict != task.VerdictCommitted || out.String() != "recovered" {
		t.Fatalf("result=%+v err=%v output=%q", result, err, out.String())
	}
}

func TestPiInterpreterRejectsExhaustedNativeCyclesAsProviderFailure(t *testing.T) {
	stdout := piNativeRetryExhaustionStream(pifixture.UUID, true)
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(
		predicate.Input{Seal: pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, io.Discard,
	)
	if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != refusalProviderFailed {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

func TestPiInterpreterKeepsTopLevelErrorStickyAcrossCycles(t *testing.T) {
	first := pievidence.Stream(pifixture.UUID, "first cycle", true)
	second := strings.Split(string(pievidence.Stream(pifixture.UUID, "final cycle", true)), "\n")[1:]
	stdout := []byte(string(first) + "\n{\"type\":\"error\",\"message\":\"native failure\"}\n" + strings.Join(second, "\n"))
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(
		predicate.Input{Seal: pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, io.Discard,
	)
	if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != refusalProviderFailed {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

func TestPiHistoricalReadOnlyPredicatesRemainStrictAndCollectible(t *testing.T) {
	stdout := pievidence.Stream(pifixture.UUID, "historical answer", true)
	for _, testCase := range []struct {
		name        string
		interpreter predicate.Interpreter
		ref         predicateref.PredicateRef
	}{
		{name: "v2", interpreter: NewReadOnlyV2Interpreter(), ref: picontract.ReadOnlyV2Reference()},
		{name: "v1", interpreter: NewLegacyInterpreter(), ref: picontract.LegacyReference()},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			var out bytes.Buffer
			result, err := testCase.interpreter.Evaluate(predicate.Input{Seal: pievidence.Seal(testCase.ref, stdout, nil)}, pievidence.Evidence{Stdout: stdout}, &out)
			if err != nil || result.Verdict != task.VerdictCommitted || out.String() != "historical answer" {
				t.Fatalf("result=%+v err=%v output=%q", result, err, out.String())
			}
		})
	}
	willRetryShape := []byte(strings.Replace(string(stdout), `"messages":`, `"willRetry":"provider-owned","messages":`, 1))
	for _, testCase := range []struct {
		name        string
		interpreter predicate.Interpreter
		ref         predicateref.PredicateRef
	}{
		{name: "v2 ignores retry field", interpreter: NewReadOnlyV2Interpreter(), ref: picontract.ReadOnlyV2Reference()},
		{name: "v1 ignores retry field", interpreter: NewLegacyInterpreter(), ref: picontract.LegacyReference()},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			var out bytes.Buffer
			result, err := testCase.interpreter.Evaluate(predicate.Input{Seal: pievidence.Seal(testCase.ref, willRetryShape, nil)}, pievidence.Evidence{Stdout: willRetryShape}, &out)
			if err != nil || result.Verdict != task.VerdictCommitted || out.String() != "historical answer" {
				t.Fatalf("result=%+v err=%v output=%q", result, err, out.String())
			}
		})
	}
	retry := piNativeRetryStream(pifixture.UUID, "current only", false)
	result, err := NewReadOnlyV2Interpreter().Evaluate(
		predicate.Input{Seal: pievidence.Seal(picontract.ReadOnlyV2Reference(), retry, nil)}, pievidence.Evidence{Stdout: retry}, io.Discard,
	)
	if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != refusalMalformed {
		t.Fatalf("historical v2 retry result=%+v err=%v", result, err)
	}
}

func TestPiInterpreterAcceptsNativeMCPEventAlongsideToolTurn(t *testing.T) {
	stdout := append([]byte(`{"type":"mcp_tool_call","server":"fixture","tool":"read"}`+"\n"), piToolStream(pifixture.UUID, "final after MCP")...)
	ref := picontract.ReferenceForMode(picontract.ModeReadOnly)
	seal := pievidence.Seal(ref, stdout, nil)
	var out bytes.Buffer
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(predicate.Input{Seal: seal}, pievidence.Evidence{Stdout: stdout}, &out)
	if err != nil || result.Verdict != task.VerdictCommitted || out.String() != "final after MCP" {
		t.Fatalf("result=%+v err=%v output=%q", result, err, out.String())
	}
}

func TestPiAcceptsEmptyTextInIntermediateToolResult(t *testing.T) {
	message := []byte(`{"role":"toolResult","content":[{"type":"text","text":""}],"toolCallId":"call-1","isError":false}`)
	parsed, err := decodeMessage(message)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.role != "toolResult" || len(parsed.text) != 0 {
		t.Fatalf("parsed intermediate result=%+v", parsed)
	}
}

func TestPiInterpreterRejectsUnsuccessfulAssistantStopReasons(t *testing.T) {
	for _, reason := range []string{"length", "error", "aborted"} {
		t.Run(reason, func(t *testing.T) {
			message := fmt.Sprintf(`{"role":"assistant","content":[{"type":"text","text":"partial"}],"stopReason":%q,"errorMessage":"provider stopped"}`, reason)
			lines := []string{
				pifixture.SessionLine(pifixture.UUID),
				`{"type":"agent_start"}`,
				`{"type":"turn_start"}`,
				`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
				fmt.Sprintf(`{"type":"message_end","message":%s}`, message),
				fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, message),
				fmt.Sprintf(`{"type":"agent_end","messages":[%s]}`, message),
			}
			stdout := []byte(strings.Join(lines, "\n"))
			seal := pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)
			var out bytes.Buffer
			result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(predicate.Input{Seal: seal}, pievidence.Evidence{Stdout: stdout}, &out)
			if err != nil || result.Verdict != task.VerdictRejected || out.Len() != 0 || result.Refusal != refusalProviderFailed {
				t.Fatalf("result=%+v err=%v output=%q", result, err, out.String())
			}
		})
	}
}

func TestPiInterpreterRejectsAssistantErrorPayloadWithSuccessfulStop(t *testing.T) {
	stdout := []byte(strings.ReplaceAll(string(pievidence.Stream(pifixture.UUID, "claimed answer", true)),
		`"stopReason":"stop"`, `"stopReason":"stop","errorMessage":"provider reported an error"`))
	seal := pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)
	var out bytes.Buffer
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(predicate.Input{Seal: seal}, pievidence.Evidence{Stdout: stdout}, &out)
	if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != refusalProviderFailed || out.Len() != 0 {
		t.Fatalf("result=%+v err=%v output=%q", result, err, out.String())
	}
}

func TestPiInterpreterRejectsToolUseAsFinalAssistantStopReason(t *testing.T) {
	toolMessage := `{"role":"assistant","content":[{"type":"toolCall","id":"call-1","name":"read","arguments":{}}],"stopReason":"toolUse"}`
	lines := []string{
		pifixture.SessionLine(pifixture.UUID),
		`{"type":"agent_start"}`,
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, toolMessage),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, toolMessage),
		fmt.Sprintf(`{"type":"agent_end","messages":[%s]}`, toolMessage),
	}
	stdout := []byte(strings.Join(lines, "\n"))
	seal := pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)
	var out bytes.Buffer
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(predicate.Input{Seal: seal}, pievidence.Evidence{Stdout: stdout}, &out)
	if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != refusalMalformed || out.Len() != 0 {
		t.Fatalf("result=%+v err=%v output=%q", result, err, out.String())
	}
}

func TestPiInterpreterRejectsAgentEndAfterNonterminalTurn(t *testing.T) {
	toolMessage := `{"role":"assistant","content":[{"type":"toolCall","id":"call-1","name":"read","arguments":{}}],"stopReason":"toolUse"}`
	finalMessage := `{"role":"assistant","content":[{"type":"text","text":"claimed final"}],"stopReason":"stop"}`
	stdout := []byte(strings.Join([]string{
		pifixture.SessionLine(pifixture.UUID),
		`{"type":"agent_start"}`,
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, toolMessage),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, toolMessage),
		fmt.Sprintf(`{"type":"agent_end","messages":[%s,%s]}`, toolMessage, finalMessage),
	}, "\n"))
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(
		predicate.Input{Seal: pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, io.Discard,
	)
	if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != refusalMalformed {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

func TestPiInterpreterRejectsInvalidTerminalAndIdentityEvidence(t *testing.T) {
	cases := []struct {
		name    string
		stdout  []byte
		expect  tasksession.SessionExpectation
		refusal string
	}{
		{name: "missing terminal", stdout: pievidence.Stream(pifixture.UUID, "answer", false), refusal: refusalIncomplete},
		{name: "wrong continuation", stdout: pievidence.Stream(pifixture.UUID, "answer", true), expect: tasksession.SessionExpectation{Required: true, ID: "123e4567-e89b-12d3-a456-426614174001"}, refusal: refusalIdentity},
		{name: "malformed", stdout: append(pievidence.Stream(pifixture.UUID, "answer", true), '\n', '{'), refusal: refusalMalformed},
		{name: "empty answer", stdout: pievidence.Stream(pifixture.UUID, "   ", true), refusal: refusalEmpty},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			ref := picontract.ReferenceForMode(picontract.ModeReadOnly)
			seal := pievidence.Seal(ref, testCase.stdout, nil)
			result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(predicate.Input{Seal: seal, ExpectedSession: testCase.expect}, pievidence.Evidence{Stdout: testCase.stdout}, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			if result.Verdict != task.VerdictRejected || result.Refusal != testCase.refusal {
				t.Fatalf("result=%+v want refusal=%q", result, testCase.refusal)
			}
		})
	}
}

func TestPiInterpreterRejectsConflictingFinalText(t *testing.T) {
	stdout := pievidence.Stream(pifixture.UUID, "answer", true)
	stdout = append(stdout, []byte(fmt.Sprintf("\n{\"type\":\"telemetry\",\"message\":%q}", "ok"))...)
	ref := picontract.ReferenceForMode(picontract.ModeReadOnly)
	seal := pievidence.Seal(ref, stdout, nil)
	result, err := NewInterpreter().Evaluate(predicate.Input{Seal: seal}, pievidence.Evidence{Stdout: stdout}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if result.Verdict != task.VerdictCommitted {
		t.Fatalf("benign trailing telemetry result=%+v", result)
	}
}

func TestPiInterpreterRejectsConflictingEmptyCompletedMessage(t *testing.T) {
	emptyMessage := `{"role":"assistant","content":[],"stopReason":"stop"}`
	nonemptyMessage := `{"role":"assistant","content":[{"type":"text","text":"late text"}],"stopReason":"stop"}`
	stdout := []byte(strings.Join([]string{
		pifixture.SessionLine(pifixture.UUID),
		`{"type":"agent_start"}`,
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, emptyMessage),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, nonemptyMessage),
		fmt.Sprintf(`{"type":"agent_end","messages":[%s]}`, nonemptyMessage),
	}, "\n"))
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(
		predicate.Input{Seal: pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, io.Discard,
	)
	if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != refusalMalformed {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

func TestPiInterpreterRejectsAgentEndTextWhenTurnTextIsEmpty(t *testing.T) {
	emptyMessage := `{"role":"assistant","content":[],"stopReason":"stop"}`
	nonemptyMessage := `{"role":"assistant","content":[{"type":"text","text":"late text"}],"stopReason":"stop"}`
	stdout := []byte(strings.Join([]string{
		pifixture.SessionLine(pifixture.UUID),
		`{"type":"agent_start"}`,
		`{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, emptyMessage),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, emptyMessage),
		fmt.Sprintf(`{"type":"agent_end","messages":[%s]}`, nonemptyMessage),
	}, "\n"))
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(
		predicate.Input{Seal: pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, io.Discard,
	)
	if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != refusalMalformed {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

func TestPiInterpreterRejectsUnknownLifecycleAfterAgentEnd(t *testing.T) {
	stdout := append(pievidence.Stream(pifixture.UUID, "answer", true), []byte("\n{\"type\":\"agent_interrupted\"}")...)
	result, err := NewInterpreter(picontract.ModeReadOnly).Evaluate(
		predicate.Input{Seal: pievidence.Seal(picontract.ReferenceForMode(picontract.ModeReadOnly), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, io.Discard,
	)
	if err != nil || result.Verdict != task.VerdictRejected || result.Refusal != refusalMalformed {
		t.Fatalf("result=%+v err=%v", result, err)
	}
}

func TestPiInterpreterBoundsUsageRows(t *testing.T) {
	state := eventState{}
	usage, err := accounting.ParseLegacy(map[string]json.RawMessage{"usage": json.RawMessage("{}")})
	if err != nil {
		t.Fatal(err)
	}
	for range accounting.MaxRows {
		appendUsage(&state, usage)
	}
	if state.semanticErr != nil || state.usage.Len() != accounting.MaxRows {
		t.Fatalf("before bound state=%+v", state)
	}
	appendUsage(&state, usage)
	if state.semanticErr == nil || state.usage.Len() != accounting.MaxRows {
		t.Fatalf("after bound state=%+v", state)
	}
}

type piCountingWriter struct{ count, max int }

func (w *piCountingWriter) Write(data []byte) (int, error) {
	w.count += len(data)
	if len(data) > w.max {
		w.max = len(data)
	}
	return len(data), nil
}
