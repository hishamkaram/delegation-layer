package interaction

import (
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pievidence "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/evidencefixture"
	pifixture "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/testsupport"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

const toolCall = `{"role":"assistant","content":[{"type":"text","text":"let me look"},{"type":"toolCall","id":"c1","name":"read","arguments":{}}],"stopReason":"toolUse"}`

func toolTurn(before ...string) []string {
	return append(
		append([]string{`{"type":"turn_start"}`}, before...),
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		`{"type":"message_end","message":`+toolCall+`}`,
		`{"type":"turn_end","message":`+toolCall+`,"toolResults":[]}`,
	)
}

// wholeRun surrounds runs with a normal beginning and end.
func wholeRun(runs ...[]string) []string {
	return join(one(bound, started), join(runs...), one(settled, idle))
}

func TestInteractiveResults(t *testing.T) {
	const header, section = "[delegate responses v1]\n", "[delegate response result_index="
	brief, guidance := userMessage("brief"), userMessage("use blue")
	failed := turn("", "error", `,"errorMessage":"overloaded"`, brief...)
	// Pi reports a retry that worked right after the message.
	retried := turn("the answer", "stop", "")
	retried = slices.Insert(retried, len(retried)-1, `{"type":"auto_retry_end","success":true,"attempt":1}`)
	for name, test := range map[string]struct {
		lines []string
		want  string
	}{
		"one answer byte-exact": {wholeRun(answered("  the answer\n\n")), "  the answer\n\n"},
		"text before a tool is no answer": {
			wholeRun(run(toolTurn(brief...), turn("the answer", "stop", ""))), "the answer",
		},
		"guidance during a tool leaves one answer": {
			wholeRun(run(toolTurn(brief...), turn("blue", "stop", "", guidance...))), "blue",
		},
		"guidance during the final text adds an answer": {
			wholeRun(run(turn("red", "stop", "", brief...), turn("blue", "stop", "", guidance...))),
			header + section + "0 origin=caller bytes=3]\nred\n" + section + "1 origin=guidance bytes=4]\nblue\n",
		},
		"a run that an extension starts adds an answer": {
			join(one(bound, started), answered("red"), one(settled, busy), run(turn("more", "stop", "")), one(settled, idle)),
			header + section + "0 origin=caller bytes=3]\nred\n" + section + "1 origin=caller bytes=4]\nmore\n",
		},
		"a retried failure adds nothing": {
			wholeRun(run(failed), one(`{"type":"auto_retry_start","attempt":1,"maxAttempts":3,"delayMs":1,"errorMessage":"overloaded"}`), run(retried)),
			"the answer",
		},
		"a turn cut off by the limit is followed by the answer": {
			wholeRun(run(turn("cut", "length", "", brief...), turn("the answer", "stop", ""))), "the answer",
		},
		"extension messages between turns and after the end": {
			wholeRun(run(toolTurn(brief...), extension(), turn("the answer", "stop", "")), extension()), "the answer",
		},
		"output after the end is ignored": {
			append(wholeRun(answered("the answer")), agentStart, "not even JSON"), "the answer",
		},
	} {
		t.Run(name, func(t *testing.T) {
			result := judge(t, tasksession.SessionExpectation{Required: true, ID: pifixture.UUID}, test.lines...)
			pievidence.RequireCommitted(t, result, test.want)
			if session := result.Interpretation.Session; session == nil || session.ConversationID != pifixture.UUID {
				t.Fatalf("session=%+v", session)
			}
		})
	}
}

func extension() []string {
	const message = `{"role":"custom","customType":"note","content":"from an extension"}`
	return []string{`{"type":"message_start","message":` + message + `}`, `{"type":"message_end","message":` + message + `}`}
}

func TestInteractiveRunsWithoutAFinalAnswerReject(t *testing.T) {
	brief := userMessage("brief")
	good := turn("an earlier answer", "stop", "", brief...)
	for name, test := range map[string]struct {
		lines   []string
		refusal string
	}{
		"nothing printed":              {nil, "invalid-output"},
		"Pi did not settle":            {join(one(bound, started), answered("x")), "incomplete-output"},
		"the last turn failed":         {wholeRun(run(good, turn("", "error", `,"errorMessage":"no quota"`))), "provider-failed"},
		"the last turn was cut off":    {wholeRun(run(good, turn("cut", "length", ""))), "provider-failed"},
		"the last answer is blank":     {wholeRun(run(good, turn(" ", "stop", ""))), "empty-output"},
		"Pi was aborted":               {join(one(bound, started), answered("x"), one(aborted, idle)), "provider-failed"},
		"an extension message is open": {join(one(bound, started), answered("x"), one(settled, extension()[0])), "invalid-output"},
	} {
		t.Run(name, func(t *testing.T) {
			lines := test.lines
			if lines == nil {
				lines = []string{""}
			}
			result := judge(t, tasksession.SessionExpectation{}, lines...)
			pievidence.RequireRejected(t, result, test.refusal)
			if len(result.Interpretation.Diagnostics) == 0 {
				t.Fatal("the rejection has no explanation")
			}
		})
	}
}

func TestInteractiveRunsNeedACleanExit(t *testing.T) {
	stdout := []byte(strings.Join(wholeRun(answered("the answer")), "\n"))
	interpreter := NewInterpreter(picontract.ModeReadOnly)
	seal := pievidence.Seal(interpreter.Reference(), stdout, nil)
	seal.ExitCode = 1
	var answer strings.Builder
	result, err := interpreter.Evaluate(predicate.Input{Seal: seal}, pievidence.Evidence{Stdout: stdout}, &answer)
	if err != nil || !strings.HasPrefix(result.Refusal, "provider-failed") || answer.Len() != 0 {
		t.Fatalf("result=%+v answer=%q err=%v", result, answer.String(), err)
	}
}
