package stream

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pievidence "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/evidencefixture"
	pifixture "github.com/hishamkaram/delegation-layer/internal/provider/pi/internal/testsupport"
)

// Pi prints a message that an extension adds as this pair of events. The usage
// is made up, to show that such a message never counts.
const (
	extensionStart = `{"type":"message_start","message":{"role":"custom","customType":"note","content":"from an extension","display":true,"usage":{"input":900,"output":900}}}`
	extensionEnd   = `{"type":"message_end","message":{"role":"custom","customType":"note","content":"from an extension","display":true,"usage":{"input":900,"output":900}}}`
)

// twoTurnStream holds one run whose first turn ended as firstTurn says, and
// whose second turn answered. slot is a line between the turns.
func twoTurnStream(firstTurn string, slot ...string) []byte {
	const final = `{"role":"assistant","content":[{"type":"text","text":"the answer"}],"stopReason":"stop","usage":{"input":3,"output":2}}`
	lines := []string{
		pifixture.SessionLine(pifixture.UUID), `{"type":"agent_start"}`, `{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, firstTurn),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, firstTurn),
	}
	lines = append(lines, slot...)
	lines = append(
		lines, `{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		fmt.Sprintf(`{"type":"message_end","message":%s}`, final),
		fmt.Sprintf(`{"type":"turn_end","message":%s,"toolResults":[]}`, final),
		fmt.Sprintf(`{"type":"agent_end","messages":[%s,%s]}`, firstTurn, final),
	)
	return []byte(strings.Join(lines, "\n"))
}

const toolTurn = `{"role":"assistant","content":[{"type":"toolCall","id":"c1","name":"read","arguments":{}}],"stopReason":"toolUse","usage":{"input":1,"output":1}}`

func TestExtensionMessagesOutsideATurnDoNotRejectTheAnswer(t *testing.T) {
	plain := twoTurnStream(toolTurn)
	settled := pievidence.WithLines(plain, `{"type":"agent_settled","aborted":false}`)
	for name, stdout := range map[string][]byte{
		"before the first turn": insertPiLineAfter(t, insertPiLineAfter(t, plain, `"agent_start"`, extensionStart), extensionStart, extensionEnd),
		"between turns":         twoTurnStream(toolTurn, extensionStart, extensionEnd, extensionStart, extensionEnd),
		"after the run":         pievidence.WithLines(plain, extensionStart, extensionEnd, `{"type":"agent_settled","aborted":false}`),
		"after settlement":      pievidence.WithLines(settled, extensionStart, extensionEnd),
	} {
		t.Run(name, func(t *testing.T) {
			for _, mode := range []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} {
				got, want := evaluatePiOutcome(t, mode, stdout), evaluatePiOutcome(t, mode, plain)
				pievidence.RequireCommitted(t, got, "the answer")
				if len(want.Interpretation.Usage) == 0 || !reflect.DeepEqual(got.Interpretation.Usage, want.Interpretation.Usage) {
					t.Fatalf("usage=%+v, want %+v", got.Interpretation.Usage, want.Interpretation.Usage)
				}
				// The recorded v9 rule keeps its result, and a recheck applies v10.
				prior := NewHistoricalV9Interpreter(mode)
				pievidence.RequireRejected(t, pievidence.Evaluate(t, prior, stdout), refusalMalformed)
				pievidence.RequireCommitted(t, recheck(t, mode, prior, stdout), "the answer")
			}
		})
	}
}

func recheck(t *testing.T, mode string, prior predicate.Interpreter, stdout []byte) pievidence.Result {
	t.Helper()
	recovery, ok := NewInterpreter(mode).(predicate.RecoveryInterpreter)
	if !ok {
		t.Fatal("the current rule cannot recheck")
	}
	var answer bytes.Buffer
	interpretation, err := recovery.Recover(predicate.Input{Seal: pievidence.Seal(prior.Reference(), stdout, nil)}, pievidence.Evidence{Stdout: stdout}, &answer)
	if err != nil {
		t.Fatal(err)
	}
	return pievidence.Result{Interpretation: interpretation, Answer: answer.String()}
}

func TestIncompleteExtensionMessagesReject(t *testing.T) {
	plain := twoTurnStream(toolTurn)
	for name, stdout := range map[string][]byte{
		"start only":                twoTurnStream(toolTurn, extensionStart),
		"start only at the end":     pievidence.WithLines(plain, extensionStart),
		"end only":                  twoTurnStream(toolTurn, extensionEnd),
		"end only at the end":       pievidence.WithLines(plain, extensionEnd),
		"another role ends it":      twoTurnStream(toolTurn, extensionStart, strings.Replace(extensionEnd, "custom", "assistant", 1)),
		"assistant message instead": twoTurnStream(toolTurn, strings.Replace(extensionStart, "custom", "assistant", 1), strings.Replace(extensionEnd, "custom", "assistant", 1)),
	} {
		t.Run(name, func(t *testing.T) {
			pievidence.RequireRejected(t, evaluatePiOutcome(t, picontract.ModeReadOnly, stdout), refusalMalformed)
		})
	}
}

// Pi goes on by itself after a turn that the output limit cut off.
func TestATurnCutOffByTheOutputLimitCanBeFollowedByAnAnswer(t *testing.T) {
	cutOff := strings.Replace(toolTurn, `"toolUse"`, `"length"`, 1)
	failed := strings.Replace(cutOff, `"length"`, `"length","errorMessage":"limit"`, 1)
	for _, mode := range []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} {
		pievidence.RequireCommitted(t, evaluatePiOutcome(t, mode, twoTurnStream(cutOff)), "the answer")
		pievidence.RequireRejected(t, pievidence.Evaluate(t, NewHistoricalV9Interpreter(mode), twoTurnStream(cutOff)), refusalProviderFailed)
		// A turn that failed for another reason still counts.
		for _, reason := range []string{"error", "aborted"} {
			stdout := threeTurnStream(strings.Replace(cutOff, `"length"`, `"`+reason+`"`, 1), cutOff)
			pievidence.RequireRejected(t, evaluatePiOutcome(t, mode, stdout), refusalProviderFailed)
		}
		// Unless Pi retried it, because a new cycle starts clean.
		retried := bytes.ReplaceAll(piNativeRetryStream(pifixture.UUID, "the answer", true), []byte(`"toolUse"`), []byte(`"length"`))
		pievidence.RequireCommitted(t, evaluatePiOutcome(t, mode, retried), "the answer")
		// An explicit error keeps the result that v9 gives it.
		prior := pievidence.Evaluate(t, NewHistoricalV9Interpreter(mode), twoTurnStream(failed))
		pievidence.RequireRejected(t, evaluatePiOutcome(t, mode, twoTurnStream(failed)), prior.Interpretation.Refusal)
		last := bytes.ReplaceAll(pievidence.Stream(pifixture.UUID, "cut", true), []byte(`"stop"`), []byte(`"length"`))
		pievidence.RequireRejected(t, evaluatePiOutcome(t, mode, last), refusalProviderFailed)
	}
}

// threeTurnStream holds one run with two turns before the one that answered.
func threeTurnStream(first, second string) []byte {
	return twoTurnStream(
		first, `{"type":"turn_start"}`,
		`{"type":"message_start","message":{"role":"assistant","content":[]}}`,
		`{"type":"message_end","message":`+second+`}`,
		`{"type":"turn_end","message":`+second+`,"toolResults":[]}`,
	)
}

func TestTextThatTheOutputLimitCutOffIsReported(t *testing.T) {
	const cutText = `{"role":"assistant","content":[{"type":"text","text":"half of"}],"stopReason":"length"}`
	codes := func(result pievidence.Result) (list []string) {
		for _, diagnostic := range result.Interpretation.Diagnostics {
			list = append(list, diagnostic.Code)
		}
		return list
	}
	for _, mode := range []string{picontract.ModeReadOnly, picontract.ModeWorkspaceWrite} {
		cut := evaluatePiOutcome(t, mode, twoTurnStream(cutText))
		pievidence.RequireCommitted(t, cut, "the answer")
		if got := codes(cut); !slices.Contains(got, "earlier_text_cut_off") {
			t.Fatalf("diagnostics=%v", got)
		}
		// Without text nothing was lost.
		plain := evaluatePiOutcome(t, mode, twoTurnStream(strings.Replace(toolTurn, `"toolUse"`, `"length"`, 1)))
		pievidence.RequireCommitted(t, plain, "the answer")
		if got := codes(plain); slices.Contains(got, "earlier_text_cut_off") {
			t.Fatalf("diagnostics=%v", got)
		}
		// v9 accepts such text only in an earlier cycle, and never reported it.
		const failure = `[{"type":"thinking"}],"stopReason":"error","errorMessage":"retryable provider error"`
		cycles := bytes.ReplaceAll(piNativeRetryStream(pifixture.UUID, "the answer", true), []byte(failure), []byte(`[{"type":"text","text":"half of"}],"stopReason":"length"`))
		for interpreter, reported := range map[predicate.Interpreter]bool{NewHistoricalV9Interpreter(mode): false, NewInterpreter(mode): true} {
			result := pievidence.Evaluate(t, interpreter, cycles)
			pievidence.RequireCommitted(t, result, "the answer")
			if got := codes(result); slices.Contains(got, "earlier_text_cut_off") != reported {
				t.Fatalf("rule=%s diagnostics=%v", interpreter.Reference().Version, got)
			}
		}
	}
}
