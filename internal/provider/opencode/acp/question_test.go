package acp

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"

	opconfig "github.com/hishamkaram/delegation-layer/internal/config"
	ocfixture "github.com/hishamkaram/delegation-layer/internal/provider/opencode/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	outputdiagnostic "github.com/hishamkaram/delegation-layer/internal/task/diagnostic"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
)

// acpUnshownError is the error OpenCode 2.6.6 gives a question it cannot show.
const acpUnshownError = "The question couldn't be shown to the user in this client. Continue without an answer: make reasonable assumptions and state them, or ask the user in your reply if you can't proceed."

// acpQuestion is the tool call lifecycle of one failed question in the shape
// OpenCode 2.6.6 sends. meta is empty or a child-session tag member.
func acpQuestion(errorText, meta string) []string {
	return []string{
		acpUpdate(acpRootSession, `{"sessionUpdate":"tool_call","toolCallId":"call_q","name":"question","title":"question","kind":"other","status":"pending","rawInput":{}`+meta+`}`),
		acpUpdate(acpRootSession, fmt.Sprintf(`{"sessionUpdate":"tool_call_update","toolCallId":"call_q","status":"failed","kind":"other","title":"question","rawInput":{"questions":[{"question":%s}]},"content":[{"type":"content","content":{"type":"text","text":%s}}],"rawOutput":{"error":%s}%s}`,
			acpQuote(acpPrivateDetail), acpQuote(errorText), acpQuote(errorText), meta)),
	}
}

func acpUnshown() []string { return acpQuestion(acpUnshownError, "") }

func diagnosticCodes(diagnostics []outputdiagnostic.OutputDiagnostic) (codes []string) {
	for _, diagnostic := range diagnostics {
		codes = append(codes, diagnostic.Code)
	}
	return codes
}

// evaluateAskingTurn replays one completed turn whose prompt contains body and
// returns its answer, diagnostics and stream.
func evaluateAskingTurn(t *testing.T, exchange acpExchange, body []string) (answer string, diagnostics []outputdiagnostic.OutputDiagnostic, lines []string) {
	t.Helper()
	prompt := append([]string{acpText(`"before"`, "Let me ask.")}, body...)
	lines = exchange.stream("end_turn", append(prompt, acpText(`"answer"`, "DONE"))...)
	driver := newACPDriver(t, exchange, nil)
	driver.start(acpTestBrief)
	driver.mustFeed(lines...)
	var sink bytes.Buffer
	result := evaluateSelection(t, acpSelectFinalRun, exchange, acpStdout(lines), &sink)
	if result.Verdict != task.VerdictCommitted {
		t.Fatalf("verdict=%q refusal=%q", result.Verdict, result.Refusal)
	}
	return sink.String(), result.Diagnostics, lines
}

// requireUnshownAtFirstFailure expects one diagnostic that locates the first
// failed tool call and copies none of its text.
func requireUnshownAtFirstFailure(t *testing.T, diagnostics []outputdiagnostic.OutputDiagnostic, lines []string) {
	t.Helper()
	first := slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, `"status":"failed"`) })
	if first < 0 {
		t.Fatal("fixture has no failed tool call")
	}
	line, offset := first+1, len(acpStdout(lines[:first]))
	if len(diagnostics) != 1 || diagnostics[0].Code != "question_unshown" || diagnostics[0].Event != uint64(line) || diagnostics[0].Offset != int64(offset) {
		t.Fatalf("diagnostics=%+v want question_unshown at line %d offset %d", diagnostics, line, offset)
	}
	if strings.Contains(fmt.Sprintf("%+v", diagnostics), acpPrivateDetail) {
		t.Fatalf("diagnostics copied provider text: %+v", diagnostics)
	}
}

// TestACPUnshownQuestionIsReportedWithTheUnchangedAnswer compares each turn
// with the same turn without the question.
func TestACPUnshownQuestionIsReportedWithTheUnchangedAnswer(t *testing.T) {
	child := `,"_meta":{"opencode/child-session":{"id":"ses_child00000000000000000000a","parentID":` + acpQuote(acpRootSession) + `,"depth":1,"title":"fixture"}}`
	fresh := acpExchange{mode: opconfig.ModeReadOnly}
	cases := map[string]struct {
		exchange acpExchange
		question []string
		reported bool
	}{
		"root question":     {fresh, acpUnshown(), true},
		"write task":        {acpExchange{mode: opconfig.ModeWorkspaceWrite}, acpUnshown(), true},
		"continuation":      {acpExchange{mode: opconfig.ModeReadOnly, expected: acpRootSession}, acpUnshown(), true},
		"subagent question": {fresh, acpQuestion(acpUnshownError, child), true},
		"two questions":     {fresh, append(acpUnshown(), acpUnshown()...), true},
		"denied by a rule":  {fresh, acpQuestion("Permission denied: question", ""), false},
		"abandoned":         {fresh, acpQuestion("Cancelled", ""), false},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			plain, none, _ := evaluateAskingTurn(t, testCase.exchange, nil)
			answer, diagnostics, lines := evaluateAskingTurn(t, testCase.exchange, testCase.question)
			if answer != plain || answer != "DONE" || len(none) != 0 {
				t.Fatalf("answer=%q without the question=%q (diagnostics %+v)", answer, plain, none)
			}
			if testCase.reported {
				requireUnshownAtFirstFailure(t, diagnostics, lines)
			} else if len(diagnostics) != 0 {
				t.Fatalf("diagnostics=%+v want none", diagnostics)
			}
		})
	}
}

// TestACPUnshownQuestionNeverPrecedesAnotherDiagnostic keeps the cause of a
// rejection first, because callers show the first diagnostic as the error.
func TestACPUnshownQuestionNeverPrecedesAnotherDiagnostic(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	badUsage := func(lines []string) []string {
		last := len(lines) - 1
		return append(lines[:last:last], strings.Replace(lines[last], `"inputTokens":13083`, `"inputTokens":-1`, 1))
	}
	refused := acpToolPermission(0, acpKind("read"))
	cases := map[string]struct {
		selection acpSelection
		lines     []string
		seal      func(*exitrecord.ProviderExitRecord)
		want      []string
	}{
		"refused permission":  {acpSelectFinalRun, badUsage(exchange.stream("cancelled", append(acpUnshown(), refused)...)), sealCancelledTurn, []string{"permission_refused", "optional_usage_unavailable", "question_unshown"}},
		"empty answer":        {acpSelectFinalRun, exchange.stream("end_turn", append(acpUnshown(), acpText("", " "))...), nil, []string{"empty_output", "answer_message_boundary_unavailable", "question_unshown"}},
		"malformed messageId": {acpSelectFinalRun, exchange.stream("end_turn", append(acpUnshown(), acpText("7", "DONE"))...), nil, []string{"invalid_output", "question_unshown"}},
		"failed turn":         {acpSelectFinalRun, exchange.stream("max_tokens", acpUnshown()...), nil, []string{"provider_failed", "question_unshown"}},
		"committed fallback":  {acpSelectFinalRun, badUsage(exchange.stream("end_turn", append(acpUnshown(), acpText("", "DONE"))...)), nil, []string{"answer_message_boundary_unavailable", "optional_usage_unavailable", "question_unshown"}},
		"acp-v1 committed":    {acpSelectWholeTurn, exchange.stream("end_turn", append(acpUnshown(), acpText(`"a"`, "DONE"))...), nil, nil},
		"acp-v1 rejected":     {acpSelectWholeTurn, exchange.stream("max_tokens", acpUnshown()...), nil, []string{"provider_failed"}},
	}
	for name, testCase := range cases {
		t.Run(name, func(t *testing.T) {
			result := evaluateSealed(t, exchange, testCase.selection, testCase.lines, testCase.seal)
			if got := diagnosticCodes(result.Diagnostics); !reflect.DeepEqual(got, testCase.want) {
				t.Fatalf("verdict=%q diagnostics=%v want %v", result.Verdict, got, testCase.want)
			}
		})
	}
}

// TestACPToolFailureOutsideThePromptIsNotReported accepts reports only from
// this task's own turn.
func TestACPToolFailureOutsideThePromptIsNotReported(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	setup, _ := exchange.setup()
	lines := exchange.stream("end_turn", acpText(`"a"`, "DONE"))
	early := append(append(append([]string{}, setup[:2]...), acpUnshown()...), lines[2:]...)
	if result := evaluateSealed(t, exchange, acpSelectFinalRun, early, nil); result.Verdict != task.VerdictCommitted || len(result.Diagnostics) != 0 {
		t.Fatalf("verdict=%q diagnostics=%+v", result.Verdict, result.Diagnostics)
	}
}

func TestACPUnshownQuestionReplaysMustAgree(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	stream := func(body ...string) []byte {
		return acpStdout(exchange.stream("end_turn", append(body, acpText(`"a"`, "DONE"))...))
	}
	with, without, moved := stream(acpUnshown()...), stream(), stream(append([]string{acpThought(acpRootSession)}, acpUnshown()...)...)
	for name, passes := range map[string][][]byte{
		"second replay loses it": {with, without}, "third replay loses it": {with, with, without},
		"second replay gains it": {without, with}, "third replay moves it": {with, with, moved},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := NewInterpreter(exchange.mode).Evaluate(acpInput(exchange, passes[0]), &replayEvidence{stdout: passes}, io.Discard); !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("disagreeing replays error=%v", err)
			}
		})
	}
}

func TestACPUnshownQuestionReadFailureIsOperational(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	stdout := acpStdout(exchange.stream("end_turn", append(acpUnshown(), acpText(`"a"`, "DONE"))...))
	at := bytes.Index(stdout, []byte(`"rawOutput":{"error":`)) + len(`"rawOutput":{"error":`)
	readErr := errors.New("tool call read failed")
	evidence := &ocfixture.Evidence{StdoutReader: &offsetFaultReader{Reader: bytes.NewReader(stdout), at: int64(at), err: readErr}}
	var answer bytes.Buffer
	if _, err := NewInterpreter(exchange.mode).Evaluate(acpInput(exchange, stdout), evidence, &answer); !errors.Is(err, readErr) || answer.Len() != 0 {
		t.Fatalf("tool call read failure error=%v answer=%d bytes", err, answer.Len())
	}
}
