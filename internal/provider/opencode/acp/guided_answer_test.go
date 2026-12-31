package acp

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	opconfig "github.com/hishamkaram/delegation-layer/internal/config"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/outputcheck"
	ocfixture "github.com/hishamkaram/delegation-layer/internal/provider/opencode/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

func acpToolStep(update, id, status string) string {
	return strings.Replace(acpTool(update, status), "call_read", id, 1)
}

func acpReason(id string) string {
	return acpUpdate(acpRootSession, `{"sessionUpdate":"agent_thought_chunk","messageId":"`+id+`:reasoning:0","content":{"type":"text","text":"thinking"}}`)
}

func acpAccepted(n int) string { return acpSteered(messageID(n), acpInjected) }

// answersOf is the pinned several-answers format: the first answer belongs to
// the caller's brief and the later ones follow guidance.
func answersOf(texts ...string) string {
	out, origin := "[delegate responses v1]\n", "caller"
	for index, text := range texts {
		out += fmt.Sprintf("[delegate response result_index=%d origin=%s bytes=%d]\n%s\n", index, origin, len(text), text)
		origin = "guidance"
	}
	return out
}

type guidedCase struct {
	body    []string
	answer  string
	refusal string
	codes   []string
	// line is the raw stdout text that the first diagnostic must point to.
	line string
}

func guidedCases() map[string]guidedCase {
	a, a2, b, c := acpText(`"A"`, "first "), acpText(`"A"`, "answer"), acpText(`"B"`, "second"), acpText(`"C"`, "third")
	start, end := acpToolStep("tool_call", "t1", "pending"), acpToolStep("tool_call_update", "t1", "completed")
	think, thinkB := acpReason("A"), acpReason("B")
	return map[string]guidedCase{
		"no guidance":                         {body: []string{a, start, end, b}, answer: "second"},
		"refused guidance":                    {body: []string{a, a2, acpSteered(messageID(1), acpPromptRequired), b}, answer: "second"},
		"during a tool":                       {body: []string{a, start, acpAccepted(1), end, thinkB, b}, answer: "second"},
		"during the text":                     {body: []string{think, a, acpAccepted(1), a2, thinkB, b}, answer: answersOf("first answer", "second")},
		"right after the text":                {body: []string{a, a2, acpAccepted(1), thinkB, b}, answer: answersOf("first answer", "second")},
		"during the text, then the end":       {body: []string{a, acpAccepted(1), a2}, answer: "first answer"},
		"during the text, then a tool":        {body: []string{a, acpAccepted(1), a2, start, end, thinkB, b}, answer: answersOf("first answer", "second"), codes: []string{"guided_message_may_be_progress"}, line: a},
		"before any text":                     {body: []string{acpAccepted(1), think, a, a2, thinkB, b}, answer: answersOf("first answer", "second")},
		"while thinking":                      {body: []string{think, acpAccepted(1), a, a2, thinkB, b}, answer: answersOf("first answer", "second")},
		"before any text, then a tool":        {body: []string{acpAccepted(1), think, a, a2, start, end, thinkB, b}, answer: "second", codes: []string{"guided_message_left_out"}, line: a},
		"early text is the last one":          {body: []string{acpAccepted(1), think, a, a2, start, end}, answer: "first answer"},
		"early text ends after a tool":        {body: []string{acpAccepted(1), a, start, end, a2}, answer: "first answer"},
		"early text continues, then another":  {body: []string{acpAccepted(1), a, start, end, a2, b}, answer: "second", codes: []string{"guided_message_left_out"}, line: a},
		"early text kept by later guidance":   {body: []string{acpAccepted(1), a, start, end, a2, acpAccepted(2), b}, answer: answersOf("first answer", "second")},
		"before any text, then only a tool":   {body: []string{acpAccepted(1), think, start, end, a, thinkB, b}, answer: "second"},
		"after a thought, then a tool first":  {body: []string{acpAccepted(1), think, start, end, a, a2, acpToolStep("tool_call", "t2", "pending"), b}, answer: "second"},
		"only a tool after the kept text":     {body: []string{a, acpAccepted(1), a2, start, end}, answer: "first answer"},
		"blank text after the kept one":       {body: []string{a, acpAccepted(1), a2, start, end, acpText(`"B"`, "\n")}, answer: "first answer", codes: []string{"guided_message_may_be_progress"}, line: a},
		"before any text, one message":        {body: []string{acpAccepted(1), think, a, a2}, answer: "first answer"},
		"after a tool, before the next text":  {body: []string{a, start, end, acpAccepted(1), thinkB, b, acpReason("C"), c}, answer: answersOf("second", "third")},
		"after a failed tool":                 {body: []string{start, acpToolStep("tool_call_update", "t1", "failed"), acpAccepted(1), a, a2, thinkB, b}, answer: answersOf("first answer", "second")},
		"one of two tools still runs":         {body: []string{start, acpToolStep("tool_call", "t2", "pending"), end, acpAccepted(1), a, a2, b}, answer: "second"},
		"thought closes the text":             {body: []string{a, a2, thinkB, acpAccepted(1), b, acpReason("C"), c}, answer: answersOf("second", "third")},
		"tool whose end was never reported":   {body: []string{start, a, a2, thinkB, acpAccepted(1), b, acpReason("C"), c}, answer: answersOf("second", "third")},
		"tool inside the kept text":           {body: []string{a, acpAccepted(1), start, end, a2, b}, answer: answersOf("first answer", "second"), codes: []string{"guided_message_may_be_progress"}, line: a},
		"text continues after a thought":      {body: []string{a, think, acpAccepted(1), a2, b}, answer: answersOf("first answer", "second")},
		"three answers":                       {body: []string{a, acpAccepted(1), a2, b, acpAccepted(2), c}, answer: answersOf("first answer", "second", "third")},
		"two messages for one answer":         {body: []string{a, acpAccepted(1), acpAccepted(2), a2, b}, answer: answersOf("first answer", "second")},
		"blank kept text":                     {body: []string{acpText(`"A"`, " \n"), acpAccepted(1), b}, answer: "second"},
		"blank final text":                    {body: []string{a, acpAccepted(1), a2, acpText(`"B"`, "\n")}, answer: "first answer"},
		"all blank":                           {body: []string{acpText(`"A"`, " "), acpAccepted(1), acpText(`"B"`, "\n")}, refusal: outputcheck.Empty},
		"child steps change nothing":          {body: []string{a, childStep(`"sessionUpdate":"tool_call","toolCallId":"t9","status":"pending"`), acpAccepted(1), a2, b}, answer: answersOf("first answer", "second")},
		"unusable steps change nothing":       {body: []string{a, acpUpdate(acpRootSession, `{"sessionUpdate":"tool_call","toolCallId":7}`), acpAccepted(1), a2, b}, answer: answersOf("first answer", "second")},
		"kept message ID is not unique":       {body: []string{a, acpAccepted(1), b, a2}, answer: "first secondanswer", codes: []string{"answer_message_boundary_ambiguous"}},
		"message without an ID":               {body: []string{a, acpAccepted(1), acpText("", "x")}, answer: "first x", codes: []string{"answer_message_boundary_unavailable"}},
		"message ID that is not text":         {body: []string{a, acpAccepted(1), acpText("7", "x")}, refusal: outputcheck.Malformed},
		"exact bytes of a single kept answer": {body: []string{acpText(`"A"`, "\n x "), acpAccepted(1), acpText(`"A"`, "\r\n\n"), acpText(`"B"`, " ")}, answer: "\n x \r\n\n"},
	}
}

func TestEveryMessageLeftOutIsCountedFromTheFirst(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	a, b, c := acpText(`"A"`, "first"), acpText(`"B"`, "second"), acpText(`"C"`, "third")
	lines := exchange.stream("end_turn",
		acpAccepted(1), a, acpToolStep("tool_call", "t1", "pending"), acpToolStep("tool_call_update", "t1", "completed"),
		acpAccepted(2), b, acpToolStep("tool_call", "t2", "pending"), acpToolStep("tool_call_update", "t2", "completed"), c)
	var answer bytes.Buffer
	result := evaluateSelection(t, acpSelectGuided, exchange, acpStdout(lines), &answer)
	if answer.String() != "third" || len(result.Diagnostics) != 1 {
		t.Fatalf("answer=%q diagnostics=%+v", answer.String(), result.Diagnostics)
	}
	if note := result.Diagnostics[0]; !strings.Contains(note.Message, " 2 ") || lines[note.Event-1] != a {
		t.Fatalf("left-out note = %+v; want both messages counted from the first", note)
	}
}

// The turn follows a bounded number of tool calls. One it cannot follow may
// still run, so guidance taken then keeps nothing extra.
func TestGuidanceAfterMoreToolsThanTheTurnFollows(t *testing.T) {
	const followed = 1024
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	tool := func(update, status string, n int) string { return acpToolStep(update, fmt.Sprintf("t%d", n), status) }
	var together, oneByOne []string
	for n := range followed + 1 {
		together = append(together, tool("tool_call", "pending", n))
		oneByOne = append(oneByOne, tool("tool_call", "pending", n), tool("tool_call_update", "completed", n))
	}
	for n := range followed {
		together = append(together, tool("tool_call_update", "completed", n))
	}
	after := []string{acpAccepted(1), acpText(`"B"`, "second"), acpText(`"C"`, "third")}
	for name, test := range map[string]struct {
		tools []string
		want  string
	}{
		"one still runs":   {together, "third"},
		"each ended first": {oneByOne, answersOf("second", "third")},
		"a message since":  {append(slices.Clone(together), acpText(`"A"`, "first"), acpReason("B")), answersOf("second", "third")},
	} {
		var answer bytes.Buffer
		lines := exchange.stream("end_turn", append(slices.Clone(test.tools), after...)...)
		result := evaluateSelection(t, acpSelectGuided, exchange, acpStdout(lines), &answer)
		if result.Verdict != task.VerdictCommitted || answer.String() != test.want {
			t.Errorf("%s: verdict=%q answer=%q", name, result.Verdict, answer.String())
		}
	}
}

func childStep(fields string) string {
	return acpUpdate(acpRootSession, `{`+fields+`,"_meta":{"opencode/child-session":{"id":"ses_child00000000000000000000a","parentID":`+acpQuote(acpRootSession)+`,"depth":1,"title":"fixture"}}}`)
}

func TestGuidedTurnKeepsEachFinishedAnswer(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	for name, test := range guidedCases() {
		t.Run(name, func(t *testing.T) {
			lines := steerable(exchange.stream("end_turn", test.body...), acpSteeringMeta)
			requireLiveCompletes(t, test.body)
			var answer bytes.Buffer
			result := evaluateSelection(t, acpSelectGuided, exchange, acpStdout(lines), &answer)
			codes := diagnosticCodes(result.Diagnostics)
			if test.refusal != "" {
				if result.Verdict != task.VerdictRejected || result.Refusal != test.refusal || answer.Len() != 0 {
					t.Fatalf("verdict=%q codes=%q answer=%q", result.Verdict, codes, answer.String())
				}
				return
			}
			if result.Verdict != task.VerdictCommitted || answer.String() != test.answer || !slices.Equal(codes, test.codes) {
				t.Fatalf("verdict=%q codes=%q want %q\n got %q\nwant %q", result.Verdict, codes, test.codes, answer.String(), test.answer)
			}
			if test.line == "" {
				return
			}
			at := result.Diagnostics[0]
			if lines[at.Event-1] != test.line || !bytes.HasPrefix(acpStdout(lines)[at.Offset:], []byte(test.line)) {
				t.Fatalf("diagnostic points to line %d offset %d", at.Event, at.Offset)
			}
		})
	}
}

func steerMessage(id string) taskinteraction.InteractionMessage {
	return taskinteraction.InteractionMessage{ID: id, Kind: "steer", TurnID: ocfixture.TaskID, Text: "hi"}
}

// requireLiveCompletes feeds body to the live protocol, sending each guidance
// message just before OpenCode answers it.
func requireLiveCompletes(t *testing.T, body []string) {
	t.Helper()
	driver := newUserDriver(t, acpSteeringMeta)
	for _, line := range body {
		if _, rest, answered := strings.Cut(line, `"id":"delegate-steer-`); answered {
			driver.mustSend(steerMessage(rest[:32]))
			driver.written(rest[:32])
		}
		driver.mustFeed(line)
	}
	driver.mustFeed(acpPromptResult(driver.promptID, "end_turn"))
	if err := driver.protocol.Complete(); err != nil {
		t.Fatalf("live turn: %v", err)
	}
}

// Without an accepted message the interactive contract gives the bytes and
// diagnostics that acp-v2 gives.
func TestUnguidedInteractiveTurnMatchesTheOrdinaryResult(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	for name, test := range acpSelectionCases() {
		stdout := acpStdout(exchange.stream("end_turn", test.body...))
		var ordinary, interactive bytes.Buffer
		want := evaluateSelection(t, acpSelectFinalRun, exchange, stdout, &ordinary)
		got := evaluateSelection(t, acpSelectGuided, exchange, stdout, &interactive)
		if got.Verdict != want.Verdict || !bytes.Equal(interactive.Bytes(), ordinary.Bytes()) || !slices.Equal(diagnosticCodes(got.Diagnostics), diagnosticCodes(want.Diagnostics)) {
			t.Errorf("%s: interactive result differs: %q %q", name, got.Verdict, diagnosticCodes(got.Diagnostics))
		}
	}
}

func evaluateGuidedReplays(exchange acpExchange, evidence *replayEvidence, out io.Writer) error {
	input := acpInput(exchange, evidence.stdout[0])
	input.Seal.Predicate = InteractiveReferenceForMode(exchange.mode)
	_, err := NewInteractiveInterpreter(exchange.mode).Evaluate(input, evidence, out)
	return err
}

func TestGuidedEvidenceIsReadThreeTimesAndMustAgree(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	stream := func(body ...string) []byte { return acpStdout(exchange.stream("end_turn", body...)) }
	a, b, tool := acpText(`"A"`, "one"), acpText(`"B"`, "two"), acpToolStep("tool_call", "t1", "pending")
	first := stream(a, acpAccepted(1), b)
	evidence := &replayEvidence{stdout: [][]byte{first}}
	if err := evaluateGuidedReplays(exchange, evidence, io.Discard); err != nil || evidence.reads != 3 {
		t.Fatalf("err=%v replays=%d, want 3", err, evidence.reads)
	}
	readErr := errors.New("evidence read failed")
	for pass := range 3 {
		evidence := &replayEvidence{stdout: [][]byte{first}, fail: map[int]error{pass: readErr}}
		if err := evaluateGuidedReplays(exchange, evidence, io.Discard); !errors.Is(err, readErr) || errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("read failure in replay %d: %v", pass+1, err)
		}
	}
	for name, passes := range map[string][][]byte{
		"guidance missing later": {first, stream(a, b)},
		"tool appears later":     {first, stream(a, acpAccepted(1), tool, b)},
		"text grows at the end":  {first, first, stream(acpText(`"A"`, "one!"), acpAccepted(1), b)},
		"text shrinks":           {first, first, stream(acpText(`"A"`, "o"), acpAccepted(1), b)},
	} {
		if err := evaluateGuidedReplays(exchange, &replayEvidence{stdout: passes}, io.Discard); !errors.Is(err, task.ErrEvidenceFault) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestReplayRefusesARepeatedGuidanceResponse(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	setup, _ := exchange.setup()
	for name, lines := range map[string][]string{
		"repeated":          exchange.stream("end_turn", acpAccepted(1), acpAccepted(1), acpText(`"A"`, "x")),
		"invalid ID":        exchange.stream("end_turn", acpSteered("x", acpInjected), acpText(`"A"`, "x")),
		"before the prompt": append(slices.Clone(setup[:1]), append([]string{acpAccepted(1)}, exchange.stream("end_turn", acpText(`"A"`, "x"))[1:]...)...),
	} {
		result := evaluateSealed(t, exchange, acpSelectGuided, lines, nil)
		if codes := diagnosticCodes(result.Diagnostics); result.Verdict != task.VerdictRejected || result.Refusal != outputcheck.Malformed {
			t.Errorf("%s: verdict=%q codes=%q", name, result.Verdict, codes)
		}
	}
}

// OpenCode can finish the turn before it answers late guidance.
func TestLateGuidanceResponseChangesNothing(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	lines := exchange.stream("end_turn", acpText(`"A"`, "done"))
	for name, test := range map[string]struct {
		late    []string
		verdict string
	}{
		"accepted":          {[]string{acpAccepted(1)}, task.VerdictCommitted},
		"refused":           {[]string{acpSteered(messageID(1), acpPromptRequired)}, task.VerdictCommitted},
		"repeated":          {[]string{acpAccepted(1), acpAccepted(1)}, task.VerdictRejected},
		"foreign string ID": {[]string{`{"jsonrpc":"2.0","id":"other","result":{}}`}, task.VerdictRejected},
	} {
		var answer bytes.Buffer
		result := evaluateSelection(t, acpSelectGuided, exchange, acpStdout(append(slices.Clone(lines), test.late...)), &answer)
		if result.Verdict != test.verdict || (test.verdict == task.VerdictCommitted) != (answer.String() == "done" && len(result.Diagnostics) == 0) {
			t.Errorf("%s: verdict=%q codes=%q answer=%q", name, result.Verdict, diagnosticCodes(result.Diagnostics), answer.String())
		}
	}
}

func TestEndedTurnNamesWhatHappenedLast(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	shown, unknown, permission := acpAsk(7, acpColor), acpAsk(7, `"q0":{"type":"number","title":"PRIVATE-CANARY"}`), acpToolPermission(8, acpKind("edit"))
	sealed := func(seal *exitrecord.ProviderExitRecord) {
		seal.Error = exectransport.InteractionFault(errors.New(strings.TrimPrefix(acpCancelledSealError, "native protocol did not complete: ")))
	}
	for name, test := range map[string]struct {
		body []string
		code string
		line string
	}{
		"question":                       {[]string{shown}, "turn_ended_after_question", shown},
		"question Delegate declined":     {[]string{unknown}, "question_declined", unknown},
		"permission after the question":  {[]string{shown, permission}, "permission_refused", permission},
		"question after the permission":  {[]string{permission, shown}, "turn_ended_after_question", shown},
		"permission after both":          {[]string{permission, shown, strings.Replace(permission, `"id":8`, `"id":9`, 1)}, "permission_refused", permission},
		"shown after a declined one":     {[]string{unknown, strings.Replace(shown, `"id":7`, `"id":9`, 1)}, "turn_ended_after_question", strings.Replace(shown, `"id":7`, `"id":9`, 1)},
		"nothing asked and nothing done": {nil, "provider_failed", ""},
	} {
		t.Run(name, func(t *testing.T) {
			lines := exchange.stream("cancelled", test.body...)
			explanation := leadingDiagnostic(t, evaluateSealed(t, exchange, acpSelectGuided, lines, sealed))
			if explanation.Code != test.code || strings.Contains(explanation.Message, "PRIVATE") {
				t.Fatalf("explanation %+v, want %s", explanation, test.code)
			}
			if test.line != "" && lines[explanation.Event-1] != test.line {
				t.Fatalf("explanation points to line %d", explanation.Event)
			}
		})
	}
	// The error text of an ordinary task never explains an interactive one.
	if got := leadingDiagnostic(t, evaluateSealed(t, exchange, acpSelectGuided, exchange.stream("cancelled", shown), sealCancelledTurn)); got.Code != "provider_failed" {
		t.Fatalf("foreign seal error explained as %s", got.Code)
	}
}

func TestDeclinedQuestionIsReportedWithTheAnswer(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	for name, question := range map[string]string{
		"unknown field": acpAsk(7, `"q0":{"type":"number"}`),
		"other mode":    strings.Replace(acpAsk(7, acpColor), `"form"`, `"url"`, 1),
	} {
		result := evaluateSealed(t, exchange, acpSelectGuided, exchange.stream("end_turn", question, acpText(`"A"`, "done")), nil)
		if codes := diagnosticCodes(result.Diagnostics); result.Verdict != task.VerdictCommitted || !slices.Equal(codes, []string{"question_declined"}) {
			t.Errorf("%s: verdict=%q codes=%q", name, result.Verdict, codes)
		}
	}
	lines := exchange.stream("end_turn", strings.ReplaceAll(acpAsk(7, acpColor), acpRootSession, "ses_other"), acpText(`"A"`, "done"))
	if result := evaluateSealed(t, exchange, acpSelectGuided, lines, nil); result.Verdict != task.VerdictRejected {
		t.Errorf("question of another session: %q", result.Verdict)
	}
}

func TestGuidedStepReadFailureIsOperational(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	stdout := acpStdout(exchange.stream("end_turn", acpToolStep("tool_call", "t_fault", "pending"), acpText(`"A"`, "x")))
	at := bytes.Index(stdout, []byte(`"t_fault"`))
	readErr := errors.New("tool read failed")
	input := acpInput(exchange, stdout)
	input.Seal.Predicate = InteractiveReferenceForMode(exchange.mode)
	evidence := &ocfixture.Evidence{StdoutReader: &offsetFaultReader{Reader: bytes.NewReader(stdout), at: int64(at), err: readErr}}
	if _, err := NewInteractiveInterpreter(exchange.mode).Evaluate(input, evidence, io.Discard); !errors.Is(err, readErr) {
		t.Fatalf("error %v", err)
	}
}
