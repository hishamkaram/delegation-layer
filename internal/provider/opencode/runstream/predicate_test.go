package runstream

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	opconfig "github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/outputcheck"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/runcontract"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/runstream/internal/eventfixture"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/runusage"
	ocfixture "github.com/hishamkaram/delegation-layer/internal/provider/opencode/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskusage "github.com/hishamkaram/delegation-layer/internal/task/usage"
)

func TestReferenceBindsModeSpecificContracts(t *testing.T) {
	for _, mode := range []string{opconfig.ModeReadOnly, opconfig.ModeWorkspaceWrite} {
		ref := runcontract.ReferenceForMode(mode)
		if ref.Adapter != opconfig.ProviderOpenCodeRun || ref.Mode != mode || ref.Version != runcontract.Version || ref.SHA256 != taskdigest.ComputeSHA256([]byte(runcontract.ContractForMode(mode))) {
			t.Fatalf("mode=%s ref=%+v", mode, ref)
		}
		if !strings.HasSuffix(runcontract.ContractForMode(mode), "\n") {
			t.Fatalf("mode=%s contract has no trailing newline", mode)
		}
	}
	if runcontract.ReferenceForMode("unknown") != (predicateref.PredicateRef{}) {
		t.Fatal("unsupported mode returned a predicate reference")
	}
}

func TestOpenCodeSuccessParsesTextIdentityAndUsage(t *testing.T) {
	stdout := eventfixture.JSONL(
		eventfixture.StepStart(ocfixture.Session),
		eventfixture.Text(ocfixture.Session, "answer "),
		eventfixture.Text(ocfixture.Session, "☃"),
		eventfixture.StepFinish(ocfixture.Session, "stop", `{"total":12,"input":4,"output":3,"reasoning":1,"cache":{"read":2,"write":1}}`, "0.004"),
	)
	var answer bytes.Buffer
	interp, err := NewInterpreter(opconfig.ModeWorkspaceWrite).Evaluate(
		predicate.Input{Seal: ocfixture.ValidSeal(stdout, opconfig.ModeWorkspaceWrite)},
		&ocfixture.Evidence{Stdout: stdout, Stderr: []byte("diagnostic")}, &answer,
	)
	if err != nil {
		t.Fatal(err)
	}
	if interp.Verdict != task.VerdictCommitted || interp.Refusal != "" || answer.String() != "answer ☃" {
		t.Fatalf("interpretation=%+v answer=%q", interp, answer.String())
	}
	if interp.Session == nil || interp.Session.Provider != opconfig.ProviderOpenCodeRun || interp.Session.ConversationID != ocfixture.Session {
		t.Fatalf("session=%+v", interp.Session)
	}
	if len(interp.Usage) != 1 {
		t.Fatalf("usage=%+v", interp.Usage)
	}
	usage := interp.Usage[0]
	if usage.Scope != taskusage.UsageScopeUnknown || usage.Source != taskusage.UsageSourceProviderEvent || usage.Reliability != taskusage.UsageReliabilityReported {
		t.Fatalf("usage identity=%+v", usage)
	}
	ocfixture.AssertInt(t, "input", usage.InputTokens, 4)
	ocfixture.AssertInt(t, "output", usage.OutputTokens, 3)
	ocfixture.AssertInt(t, "reasoning", usage.ThinkingTokens, 1)
	ocfixture.AssertInt(t, "total", usage.TotalTokens, 12)
	ocfixture.AssertInt(t, "cache read", usage.CacheReadTokens, 2)
	ocfixture.AssertInt(t, "cache write", usage.CacheCreationTokens, 1)
	if usage.EstimatedCostUSD == nil || *usage.EstimatedCostUSD != "0.004" {
		t.Fatalf("cost=%+v", usage.EstimatedCostUSD)
	}
	if err := taskinterpretation.ValidateInterpretation(interp); err != nil {
		t.Fatalf("interpretation validation: %v", err)
	}
}

func TestCurrentOpenCodeInterpreterWarnsOnUnreliableUsage(t *testing.T) {
	stdout := eventfixture.JSONL(eventfixture.StepStart(ocfixture.Session), eventfixture.Text(ocfixture.Session, "answer"), eventfixture.StepFinish(ocfixture.Session, "stop", `{"total":-1}`, "0.004"))
	var answer bytes.Buffer
	interp, err := NewInterpreter(opconfig.ModeReadOnly).Evaluate(predicate.Input{Seal: ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly)}, &ocfixture.Evidence{Stdout: stdout}, &answer)
	if err != nil || interp.Verdict != task.VerdictCommitted || answer.String() != "answer" {
		t.Fatalf("interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
	if len(interp.Diagnostics) != 1 || interp.Diagnostics[0].Code != "optional_usage_unavailable" || strings.Contains(interp.Diagnostics[0].Message, "tokens") {
		t.Fatalf("usage diagnostics=%+v", interp.Diagnostics)
	}
	if len(interp.Usage) != 1 || interp.Usage[0].Reliability != taskusage.UsageReliabilityUnreliable || interp.Usage[0].TotalTokens != nil {
		t.Fatalf("unreliable usage=%+v", interp.Usage)
	}
}

func TestCurrentOpenCodeDiagnosticDoesNotExposeProviderText(t *testing.T) {
	secret := "provider-secret-value"
	stdout := eventfixture.JSONL(
		eventfixture.StepStart(ocfixture.Session),
		eventfixture.Text(ocfixture.Session, "answer"),
		fmt.Sprintf(`{"type":"error","sessionID":%q,"error":{"name":%q}}`, ocfixture.Session, secret),
		eventfixture.StepFinish(ocfixture.Session, "stop", `{}`, "0"),
	)
	result, err := NewInterpreter(opconfig.ModeReadOnly).Evaluate(predicate.Input{Seal: ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly)}, &ocfixture.Evidence{Stdout: stdout}, io.Discard)
	if err != nil || result.Verdict != task.VerdictRejected || len(result.Diagnostics) == 0 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	for _, diagnostic := range result.Diagnostics {
		if strings.Contains(diagnostic.Code, secret) || strings.Contains(diagnostic.Message, secret) {
			t.Fatalf("provider text leaked through diagnostic: %+v", diagnostic)
		}
	}
}

func TestCurrentInterpreterSkipsLargeOpaqueToolOutputAndDuplicateMetadata(t *testing.T) {
	opaque := strings.Repeat("x", controlrecord.MaxControlRecordSize+4096)
	tool := fmt.Sprintf(`{"type":"tool_use","sessionID":%q,"part":{"type":"tool","tool":"read","state":{"status":"completed","output":%q,"metadata":{"same":1,"same":2}}},"metadata":{"same":1,"same":2}}`, ocfixture.Session, opaque)
	stdout := eventfixture.JSONL(eventfixture.StepStart(ocfixture.Session), tool, eventfixture.Text(ocfixture.Session, "small answer"), eventfixture.StepFinish(ocfixture.Session, "stop", `{}`, "0"))
	var answer bytes.Buffer
	interpretation, err := NewInterpreter(opconfig.ModeReadOnly).Evaluate(predicate.Input{Seal: ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly)}, &ocfixture.Evidence{Stdout: stdout}, &answer)
	if err != nil || interpretation.Verdict != task.VerdictCommitted || answer.String() != "small answer" {
		t.Fatalf("interpretation=%+v answer=%q err=%v", interpretation, answer.String(), err)
	}
}

func TestCurrentInterpreterStreamsThirtyTwoMiBOpenCodeAnswer(t *testing.T) {
	answerText := strings.Repeat("a", (32<<20)+1)
	stdout := eventfixture.JSONL(eventfixture.StepStart(ocfixture.Session), eventfixture.Text(ocfixture.Session, answerText), eventfixture.StepFinish(ocfixture.Session, "stop", `{}`, "0"))
	var sink ocfixture.CountingWriter
	interpretation, err := NewInterpreter(opconfig.ModeReadOnly).Evaluate(predicate.Input{Seal: ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly)}, &ocfixture.Evidence{Stdout: stdout}, &sink)
	if err != nil || interpretation.Verdict != task.VerdictCommitted || sink.Count != len(answerText) || sink.Max > 64<<10 {
		t.Fatalf("interpretation=%+v count=%d max=%d err=%v", interpretation, sink.Count, sink.Max, err)
	}
}

func TestCurrentInterpreterStreamsFragmentedOpenCodeAnswer(t *testing.T) {
	const fragments = 2048
	lines := make([]string, 0, fragments+2)
	lines = append(lines, eventfixture.StepStart(ocfixture.Session))
	for range fragments {
		lines = append(lines, eventfixture.Text(ocfixture.Session, "x"))
	}
	lines = append(lines, eventfixture.StepFinish(ocfixture.Session, "stop", `{}`, "0"))
	var answer bytes.Buffer
	interpretation, err := NewInterpreter(opconfig.ModeReadOnly).Evaluate(
		predicate.Input{Seal: ocfixture.ValidSeal(eventfixture.JSONL(lines...), opconfig.ModeReadOnly)},
		&ocfixture.Evidence{Stdout: eventfixture.JSONL(lines...)}, &answer,
	)
	if err != nil || interpretation.Verdict != task.VerdictCommitted || answer.String() != strings.Repeat("x", fragments) {
		t.Fatalf("interpretation=%+v answer length=%d err=%v", interpretation, answer.Len(), err)
	}
}

func TestCurrentInterpreterRecoversHistoricalWireWithoutChangingSeal(t *testing.T) {
	stdout := eventfixture.JSONL(eventfixture.StepStart(ocfixture.Session), eventfixture.Text(ocfixture.Session, "recovered"), eventfixture.StepFinish(ocfixture.Session, "stop", `{}`, "0"))
	current := NewInterpreter(opconfig.ModeReadOnly)
	recoverable, ok := current.(interface {
		Target() predicateref.PredicateRef
		CanRecover(predicateref.PredicateRef) bool
		Recover(predicate.Input, predicate.Evidence, io.Writer) (taskinterpretation.Interpretation, error)
	})
	if !ok || recoverable.CanRecover(current.Reference()) {
		t.Fatal("current OpenCode interpreter recovery mapping is incorrect")
	}
	for _, historical := range []predicate.Interpreter{
		NewHistoricalCurrentInterpreter(opconfig.ModeReadOnly),
		NewHistoricalCurrentV3Interpreter(opconfig.ModeReadOnly),
		NewHistoricalCurrentV4Interpreter(opconfig.ModeReadOnly),
	} {
		t.Run(historical.Reference().Version, func(t *testing.T) {
			seal := ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly)
			seal.Predicate = historical.Reference()
			input := predicate.Input{Seal: seal}
			if !recoverable.CanRecover(historical.Reference()) {
				t.Fatal("current OpenCode interpreter does not recover historical predicate")
			}
			var answer bytes.Buffer
			interpretation, err := recoverable.Recover(input, &ocfixture.Evidence{Stdout: stdout}, &answer)
			if err != nil || interpretation.Verdict != task.VerdictCommitted || answer.String() != "recovered" || !input.Seal.Predicate.Equal(historical.Reference()) {
				t.Fatalf("recovery interpretation=%+v answer=%q err=%v seal=%+v", interpretation, answer.String(), err, input.Seal.Predicate)
			}
		})
	}
}

func TestCurrentInterpreterAllowsLaterStepsAfterIntermediateStop(t *testing.T) {
	stdout := eventfixture.JSONL(
		eventfixture.StepStart(ocfixture.Session),
		eventfixture.Tool(ocfixture.Session, "read"),
		eventfixture.StepFinish(ocfixture.Session, "stop", `{}`, "0"),
		eventfixture.StepStart(ocfixture.Session),
		eventfixture.Text(ocfixture.Session, "final answer"),
		eventfixture.StepFinish(ocfixture.Session, "stop", `{}`, "0"),
	)
	var answer bytes.Buffer
	interp, err := NewInterpreter(opconfig.ModeReadOnly).Evaluate(
		predicate.Input{Seal: ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly)}, &ocfixture.Evidence{Stdout: stdout}, &answer,
	)
	if err != nil || interp.Verdict != task.VerdictCommitted || answer.String() != "final answer" {
		t.Fatalf("interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}

	strictSeal := ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly)
	strictSeal.Predicate = runcontract.HistoricalCurrentV4ReferenceForMode(opconfig.ModeReadOnly)
	answer.Reset()
	interp, err = NewHistoricalCurrentV4Interpreter(opconfig.ModeReadOnly).Evaluate(
		predicate.Input{Seal: strictSeal}, &ocfixture.Evidence{Stdout: stdout}, &answer,
	)
	if err != nil || interp.Verdict != task.VerdictCommitted || answer.String() != "final answer" {
		t.Fatalf("historical interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
}

func TestCurrentInterpreterAllowsEmptyRepeatedStepStart(t *testing.T) {
	stdout := eventfixture.JSONL(
		eventfixture.StepStart(ocfixture.Session),
		eventfixture.StepStart(ocfixture.Session),
		eventfixture.Text(ocfixture.Session, "final answer"),
		eventfixture.StepFinish(ocfixture.Session, "stop", `{}`, "0"),
	)
	var answer bytes.Buffer
	interp, err := NewInterpreter(opconfig.ModeReadOnly).Evaluate(
		predicate.Input{Seal: ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly)}, &ocfixture.Evidence{Stdout: stdout}, &answer,
	)
	if err != nil || interp.Verdict != task.VerdictCommitted || answer.String() != "final answer" {
		t.Fatalf("interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
	strict := ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly)
	strict.Predicate = runcontract.HistoricalCurrentV4ReferenceForMode(opconfig.ModeReadOnly)
	answer.Reset()
	interp, err = NewHistoricalCurrentV4Interpreter(opconfig.ModeReadOnly).Evaluate(
		predicate.Input{Seal: strict}, &ocfixture.Evidence{Stdout: stdout}, &answer,
	)
	if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != outputcheck.Malformed || answer.Len() != 0 {
		t.Fatalf("historical interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
}

func TestCurrentInterpreterRejectsRepeatedStepStartAfterContent(t *testing.T) {
	stdout := eventfixture.JSONL(
		eventfixture.StepStart(ocfixture.Session),
		eventfixture.Text(ocfixture.Session, "partial"),
		eventfixture.StepStart(ocfixture.Session),
		eventfixture.Text(ocfixture.Session, "final"),
		eventfixture.StepFinish(ocfixture.Session, "stop", `{}`, "0"),
	)
	var answer bytes.Buffer
	interp, err := NewInterpreter(opconfig.ModeReadOnly).Evaluate(
		predicate.Input{Seal: ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly)}, &ocfixture.Evidence{Stdout: stdout}, &answer,
	)
	if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != outputcheck.Malformed || answer.Len() != 0 {
		t.Fatalf("interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
}

func TestCurrentInterpreterRequiresTheLatestStepToStop(t *testing.T) {
	stdout := eventfixture.JSONL(
		eventfixture.StepStart(ocfixture.Session),
		eventfixture.Text(ocfixture.Session, "intermediate"),
		eventfixture.StepFinish(ocfixture.Session, "stop", `{}`, "0"),
		eventfixture.StepStart(ocfixture.Session),
		eventfixture.Text(ocfixture.Session, "unfinished"),
	)
	var answer bytes.Buffer
	interp, err := NewInterpreter(opconfig.ModeReadOnly).Evaluate(
		predicate.Input{Seal: ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly)}, &ocfixture.Evidence{Stdout: stdout}, &answer,
	)
	if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != outputcheck.Incomplete || answer.Len() != 0 {
		t.Fatalf("interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
}

func TestOpenCodeAllowsToolStepsButUsesOnlyText(t *testing.T) {
	stdout := eventfixture.JSONL(
		eventfixture.StepStart(ocfixture.Session),
		eventfixture.Text(ocfixture.Session, "first "),
		eventfixture.Tool(ocfixture.Session, "read"),
		eventfixture.StepFinish(ocfixture.Session, "tool-calls", `{}`, "0"),
		eventfixture.StepStart(ocfixture.Session),
		eventfixture.Text(ocfixture.Session, "final"),
		eventfixture.StepFinish(ocfixture.Session, "stop", `{}`, "0"),
	)
	var answer bytes.Buffer
	interp, err := NewInterpreter(opconfig.ModeReadOnly).Evaluate(
		predicate.Input{Seal: ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly)}, &ocfixture.Evidence{Stdout: stdout}, &answer,
	)
	if err != nil || interp.Verdict != task.VerdictCommitted || answer.String() != "final" {
		t.Fatalf("interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
	historicalSeal := ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly)
	historicalSeal.Predicate = runcontract.HistoricalReferenceForMode(opconfig.ModeReadOnly)
	answer.Reset()
	interp, err = NewHistoricalCurrentInterpreter(opconfig.ModeReadOnly).Evaluate(
		predicate.Input{Seal: historicalSeal}, &ocfixture.Evidence{Stdout: stdout}, &answer,
	)
	if err != nil || interp.Verdict != task.VerdictCommitted || answer.String() != "first final" {
		t.Fatalf("historical interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
}

func TestOpenCodeAllowsRecoverableToolErrors(t *testing.T) {
	stdout := eventfixture.JSONL(
		eventfixture.StepStart(ocfixture.Session),
		`{"type":"tool_use","sessionID":"`+ocfixture.Session+`","part":{"type":"tool","tool":"read","state":{"status":"error","error":"transient read failure"}}}`,
		eventfixture.StepFinish(ocfixture.Session, "tool-calls", `{}`, "0"),
		eventfixture.StepStart(ocfixture.Session),
		eventfixture.Text(ocfixture.Session, "retried successfully"),
		eventfixture.StepFinish(ocfixture.Session, "stop", `{}`, "0"),
	)
	var answer bytes.Buffer
	interp, err := NewInterpreter(opconfig.ModeReadOnly).Evaluate(
		predicate.Input{Seal: ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly)}, &ocfixture.Evidence{Stdout: stdout}, &answer,
	)
	if err != nil || interp.Verdict != task.VerdictCommitted || answer.String() != "retried successfully" {
		t.Fatalf("interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
}

func TestOpenCodeRequiresNonWhitespaceTerminalText(t *testing.T) {
	stdout := eventfixture.JSONL(
		eventfixture.StepStart(ocfixture.Session),
		eventfixture.Text(ocfixture.Session, "intermediate text"),
		eventfixture.StepFinish(ocfixture.Session, "tool-calls", `{}`, "0"),
		eventfixture.StepStart(ocfixture.Session),
		eventfixture.Text(ocfixture.Session, "  \n\t"),
		eventfixture.StepFinish(ocfixture.Session, "stop", `{}`, "0"),
	)
	var answer bytes.Buffer
	interp, err := NewInterpreter(opconfig.ModeReadOnly).Evaluate(
		predicate.Input{Seal: ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly)}, &ocfixture.Evidence{Stdout: stdout}, &answer,
	)
	if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != outputcheck.Empty || answer.Len() != 0 {
		t.Fatalf("interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
	}
}

func TestOpenCodeRejectsMalformedMissingTerminalAndConflictingIdentity(t *testing.T) {
	cases := []struct {
		name   string
		stdout []byte
	}{
		{name: "missing terminal", stdout: eventfixture.JSONL(eventfixture.StepStart(ocfixture.Session), eventfixture.Text(ocfixture.Session, "answer"))},
		{name: "unknown event", stdout: eventfixture.JSONL(eventfixture.StepStart(ocfixture.Session), `{"type":"new_event","sessionID":"`+ocfixture.Session+`"}`)},
		{name: "duplicate keys", stdout: []byte(fmt.Sprintf(`{"type":"step_start","type":"text","sessionID":%q,"part":{"type":"step-start"}}`, ocfixture.Session))},
		{name: "conflicting identity", stdout: eventfixture.JSONL(eventfixture.StepStart(ocfixture.Session), eventfixture.Text("ses_other", "answer"))},
		{name: "event after terminal", stdout: eventfixture.JSONL(eventfixture.StepStart(ocfixture.Session), eventfixture.Text(ocfixture.Session, "answer"), eventfixture.StepFinish(ocfixture.Session, "stop", `{}`, "0"), eventfixture.Text(ocfixture.Session, "late"))},
		{name: "invalid UTF-8", stdout: append(eventfixture.JSONL(eventfixture.StepStart(ocfixture.Session), eventfixture.Text(ocfixture.Session, "answer")), []byte("\n\xff")...)},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var answer bytes.Buffer
			interp, err := NewInterpreter(opconfig.ModeReadOnly).Evaluate(
				predicate.Input{Seal: ocfixture.ValidSeal(testCase.stdout, opconfig.ModeReadOnly)}, &ocfixture.Evidence{Stdout: testCase.stdout}, &answer,
			)
			if err != nil || interp.Verdict != task.VerdictRejected || answer.Len() != 0 || interp.Refusal != outputcheck.Malformed && interp.Refusal != outputcheck.Incomplete {
				t.Fatalf("interpretation=%+v answer=%q err=%v", interp, answer.String(), err)
			}
		})
	}
}

func TestOpenCodeRejectsProviderAndIdentityFailures(t *testing.T) {
	stdout := eventfixture.JSONL(eventfixture.StepStart(ocfixture.Session), eventfixture.Text(ocfixture.Session, "answer"), eventfixture.StepFinish(ocfixture.Session, "stop", `{}`, "0"))
	wrongSession := "ses_otherSession_123"
	for _, input := range []predicate.Input{
		{Seal: ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly), ExpectedSession: tasksession.SessionExpectation{Required: true, ID: wrongSession}},
		{Seal: ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly), RecordedSession: &tasksession.SessionIdentity{Provider: opconfig.ProviderOpenCodeRun, ConversationID: wrongSession}},
		{Seal: ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly), RecordedSession: &tasksession.SessionIdentity{Provider: "other:provider", ConversationID: ocfixture.Session}},
	} {
		var answer bytes.Buffer
		interp, err := NewInterpreter(opconfig.ModeReadOnly).Evaluate(input, &ocfixture.Evidence{Stdout: stdout}, &answer)
		if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != outputcheck.Identity || answer.Len() != 0 {
			t.Fatalf("identity interpretation=%+v err=%v", interp, err)
		}
	}

	failure := eventfixture.JSONL(eventfixture.StepStart(ocfixture.Session), `{"type":"error","sessionID":"`+ocfixture.Session+`","error":{"name":"APIError"}}`)
	var answer bytes.Buffer
	interp, err := NewInterpreter(opconfig.ModeReadOnly).Evaluate(predicate.Input{Seal: ocfixture.ValidSeal(failure, opconfig.ModeReadOnly)}, &ocfixture.Evidence{Stdout: failure}, &answer)
	if err != nil || interp.Verdict != task.VerdictRejected || interp.Refusal != outputcheck.ProviderFailed {
		t.Fatalf("provider failure interpretation=%+v err=%v", interp, err)
	}

	nonzero := ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly)
	nonzero.ExitCode = 7
	interp, err = NewInterpreter(opconfig.ModeReadOnly).Evaluate(predicate.Input{Seal: nonzero}, &ocfixture.Evidence{Stdout: stdout}, &answer)
	if err != nil || interp.Verdict != task.VerdictRejected || !strings.HasPrefix(interp.Refusal, outputcheck.ProviderFailed) {
		t.Fatalf("nonzero interpretation=%+v err=%v", interp, err)
	}
}

func TestOpenCodeAnswerWriterFailuresRemainOperational(t *testing.T) {
	stdout := eventfixture.JSONL(eventfixture.StepStart(ocfixture.Session), eventfixture.Text(ocfixture.Session, strings.Repeat("a", answerChunkBytes+10)), eventfixture.StepFinish(ocfixture.Session, "stop", `{}`, "0"))
	writeErr := errors.New("answer write failed")
	interp, err := NewInterpreter(opconfig.ModeReadOnly).Evaluate(predicate.Input{Seal: ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly)}, &ocfixture.Evidence{Stdout: stdout}, &ocfixture.FailingWriter{Err: writeErr})
	if !errors.Is(err, writeErr) || interp.Verdict != "" {
		t.Fatalf("interpretation=%+v err=%v", interp, err)
	}

	readErr := errors.New("stdout read failed")
	interp, err = NewInterpreter(opconfig.ModeReadOnly).Evaluate(predicate.Input{Seal: ocfixture.ValidSeal(stdout, opconfig.ModeReadOnly)}, &ocfixture.Evidence{StdoutReader: &ocfixture.ErrorReader{Data: stdout, Err: readErr}}, &bytes.Buffer{})
	if !errors.Is(err, readErr) || interp.Verdict != "" {
		t.Fatalf("interpretation=%+v err=%v", interp, err)
	}
}

func TestOpenCodeBoundsUsageRows(t *testing.T) {
	state := newEventState()
	usage := runusage.Unavailable()
	for range maxUsageRows {
		appendUsage(&state, usage)
	}
	if state.semanticErr != nil || len(state.usage) != maxUsageRows {
		t.Fatalf("before bound state=%+v", state)
	}
	appendUsage(&state, usage)
	if state.semanticErr == nil || len(state.usage) != maxUsageRows {
		t.Fatalf("after bound state=%+v", state)
	}
}
