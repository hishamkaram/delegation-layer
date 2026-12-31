package interaction_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxinteraction "github.com/hishamkaram/delegation-layer/internal/provider/codex/interaction"
	cxfixture "github.com/hishamkaram/delegation-layer/internal/provider/codex/internal/evidencefixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskinterpretation "github.com/hishamkaram/delegation-layer/internal/task/interpretation"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

const (
	firstMessage  = "0123456789abcdef0123456789abcdef"
	secondMessage = "fedcba9876543210fedcba9876543210"
)

func returnedMessage(turnID, clientID string) string {
	return rootNotification("item/completed", fmt.Sprintf(`,"turnId":%q,"item":{"type":"userMessage","id":"user-%s","clientId":%s,"content":[]}`, turnID, turnID, clientID))
}

func quoted(id string) string { return fmt.Sprintf("%q", id) }

func steerAccepted(id string) string {
	return fmt.Sprintf(`{"id":"delegate-steer-%s","result":{"turnId":"turn-1"}}`, id)
}

func steerRefused(id, failure string) string {
	return fmt.Sprintf(`{"id":"delegate-steer-%s","error":%s}`, id, failure)
}

// steeredSession is a live turn that has started and has been sent guidance.
func steeredSession(t *testing.T) *liveSession {
	t.Helper()
	_, _, profile := interactiveRequest(t, cxcontract.Mode)
	session := startLiveSession(t, profile, tasksession.SessionExpectation{}, nil)
	session.feedAll(t, joinTrace(nativeSetupTrace(), coreTurnTrace()[:1]))
	frame, err := session.protocol.Encode(taskinteraction.InteractionMessage{ID: firstMessage, TurnID: "turn-1", Kind: "steer", Text: "look again"})
	if err != nil {
		t.Fatal(err)
	}
	var sent struct {
		ID     string
		Method string
		Params struct{ ThreadID, ExpectedTurnID, ClientUserMessageID string }
	}
	if err = json.Unmarshal(frame, &sent); err != nil {
		t.Fatal(err)
	}
	if sent.ID != "delegate-steer-"+firstMessage || sent.Method != "turn/steer" || sent.Params.ThreadID != cxfixture.ThreadID ||
		sent.Params.ExpectedTurnID != "turn-1" || sent.Params.ClientUserMessageID != firstMessage {
		t.Fatalf("guidance frame=%s", frame)
	}
	session.events = nil
	return session
}

func deliveries(session *liveSession) []taskinteraction.InteractionDelivery {
	var found []taskinteraction.InteractionDelivery
	for _, event := range session.events {
		if event.Delivery != nil {
			found = append(found, *event.Delivery)
		}
	}
	return found
}

func TestGuidanceIsAcknowledgedOnlyWhenCodexReturnsIt(t *testing.T) {
	acknowledged := []taskinteraction.InteractionDelivery{{MessageID: firstMessage, State: "acknowledged"}}
	otherThread := strings.Replace(returnedMessage("turn-1", quoted(firstMessage)), cxfixture.ThreadID, "other-thread", 1)
	for name, test := range map[string]struct {
		lines []string
		want  []taskinteraction.InteractionDelivery
	}{
		"accepted only":        {[]string{steerAccepted(firstMessage)}, nil},
		"accepted, returned":   {[]string{steerAccepted(firstMessage), returnedMessage("turn-1", quoted(firstMessage))}, acknowledged},
		"returned, accepted":   {[]string{returnedMessage("turn-1", quoted(firstMessage)), steerAccepted(firstMessage)}, acknowledged},
		"returned twice":       {[]string{returnedMessage("turn-1", quoted(firstMessage)), returnedMessage("turn-1", quoted(firstMessage))}, acknowledged},
		"another client's id":  {[]string{returnedMessage("turn-1", quoted(secondMessage))}, nil},
		"no id":                {[]string{returnedMessage("turn-1", "null")}, nil},
		"on another thread":    {[]string{otherThread}, nil},
		"started, not entered": {[]string{strings.Replace(returnedMessage("turn-1", quoted(firstMessage)), "item/completed", "item/started", 1)}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			session := steeredSession(t)
			session.feedAll(t, test.lines)
			if got := deliveries(session); !slices.Equal(got, test.want) {
				t.Fatalf("deliveries=%+v, want %+v", got, test.want)
			}
		})
	}
}

func TestRefusedGuidanceKeepsTheReasonFromCodex(t *testing.T) {
	for failure, want := range map[string]string{
		`{"code":-32600,"message":"no active turn to steer"}`: "no active turn to steer",
		`{"code":-32600,"message":" "}`:                       "Codex rejected steering",
		`{"code":-32600}`:                                     "Codex rejected steering",
		`{"code":-32600,"message":7}`:                         "Codex rejected steering",
		`{"message":"` + strings.Repeat("x", 1<<20) + `"}`:    "Codex rejected steering",
	} {
		session := steeredSession(t)
		session.feedAll(t, []string{steerRefused(firstMessage, failure)})
		if got := deliveries(session); len(got) != 1 || got[0] != (taskinteraction.InteractionDelivery{MessageID: firstMessage, State: "rejected", Reason: want}) {
			t.Fatalf("%.60s: deliveries=%+v", failure, got)
		}
	}
}

func TestContradictoryGuidanceEvidenceStopsTheProtocol(t *testing.T) {
	refusal := steerRefused(firstMessage, `{"code":-32600,"message":"no"}`)
	for name, test := range map[string]struct {
		before []string
		line   string
		want   error
	}{
		"refused after it returned": {[]string{returnedMessage("turn-1", quoted(firstMessage))}, refusal, taskinteraction.ErrInteractionConflict},
		"returned after refusal":    {[]string{refusal}, returnedMessage("turn-1", quoted(firstMessage)), taskinteraction.ErrInteractionConflict},
		"answered twice":            {[]string{steerAccepted(firstMessage)}, steerAccepted(firstMessage), taskinteraction.ErrInteractionConflict},
		"answer nobody asked for":   {nil, steerAccepted(secondMessage), taskinteraction.ErrInteractionRequest},
		"accepted for another turn": {nil, strings.Replace(steerAccepted(firstMessage), "turn-1", "turn-2", 1), taskfault.ErrIdentityMismatch},
		"returned on another turn":  {nil, returnedMessage("turn-2", quoted(firstMessage)), taskinteraction.ErrInteractionConflict},
	} {
		t.Run(name, func(t *testing.T) {
			session := steeredSession(t)
			session.feedAll(t, test.before)
			if _, err := session.feed(test.line); !errors.Is(err, test.want) {
				t.Fatalf("err=%v, want %v", err, test.want)
			}
		})
	}
}

// Earlier revisions acknowledged the accepted request, and tasks recorded with
// them keep that meaning.
func TestRecordedRevisionStillAcknowledgesTheAcceptedRequest(t *testing.T) {
	session := recordedSession(t, cxinteraction.Tolerant)
	session.feedAll(t, joinTrace(nativeSetupTrace(), coreTurnTrace()[:1]))
	frame, err := session.protocol.Encode(taskinteraction.InteractionMessage{ID: firstMessage, TurnID: "turn-1", Kind: "steer", Text: "look again"})
	if err != nil || bytes.Contains(frame, []byte("clientUserMessageId")) {
		t.Fatalf("frame=%s err=%v", frame, err)
	}
	session.feedAll(t, []string{steerAccepted(firstMessage), returnedMessage("turn-1", quoted(firstMessage))})
	if got := deliveries(session); len(got) != 1 || got[0].State != "acknowledged" {
		t.Fatalf("deliveries=%+v", got)
	}
}

// reportsOmission reports whether the only diagnostic locates this record.
func reportsOmission(result taskinterpretation.Interpretation, lines []string, record string) bool {
	line := slices.Index(lines, record)
	return line >= 0 && len(result.Diagnostics) == 1 && result.Diagnostics[0].Code == "possible_answer_omitted" &&
		result.Diagnostics[0].Event == uint64(line)+1 &&
		result.Diagnostics[0].Offset == int64(len(strings.Join(lines[:line], "\n")))+1
}

func TestARejectedTurnStillReportsLeftOutText(t *testing.T) {
	unmarked := strings.Replace(finalMessage("item-1", traceAnswer), `"phase":"final_answer"`, `"phase":null`, 1)
	lines := joinTrace(nativeSetupTrace(), coreTurnTrace()[:1],
		[]string{unmarked, returnedMessage("turn-1", quoted(firstMessage)), finalMessage("item-2", " "), rootTurnCompleted("turn-1", `"status":"completed"`)})
	result, _ := traceRun{revision: cxinteraction.Current, lines: lines}.evaluate(t)
	if result.Verdict != task.VerdictRejected || len(result.Diagnostics) != 2 {
		t.Fatalf("result=%+v", result)
	}
	// The cause of the rejection stays first.
	result.Diagnostics = result.Diagnostics[1:]
	if !reportsOmission(result, lines, unmarked) {
		t.Fatalf("diagnostics=%+v", result.Diagnostics)
	}
}

func TestEveryAnswerOfASteeredTurnIsPublished(t *testing.T) {
	const second = "second answer"
	guided := func(lines ...string) []string {
		return joinTrace(nativeSetupTrace(), coreTurnTrace()[:1], lines, []string{rootTurnCompleted("turn-1", `"status":"completed"`)})
	}
	returned := returnedMessage("turn-1", quoted(firstMessage))
	foreign := returnedMessage("turn-1", quoted("another-client"))
	unmarked := strings.Replace(finalMessage("item-1", traceAnswer), `"phase":"final_answer"`, `"phase":null`, 1)
	both := []string{traceAnswer, second}
	for name, test := range map[string]struct {
		lines []string
		want  []string
	}{
		"during a command":                 {guided(returned, steerAccepted(firstMessage), finalMessage("item-1", traceAnswer)), []string{traceAnswer}},
		"after the first answer":           {guided(finalMessage("item-1", traceAnswer), returned, finalMessage("item-2", second)), both},
		"from another client":              {guided(finalMessage("item-1", second), foreign, finalMessage("item-2", traceAnswer)), []string{traceAnswer}},
		"after text without a phase":       {guided(unmarked, returned, finalMessage("item-2", second)), []string{second}},
		"last text without a phase counts": {guided(returned, unmarked), []string{traceAnswer}},
	} {
		t.Run(name, func(t *testing.T) {
			result, answer := traceRun{revision: cxinteraction.Current, lines: test.lines}.evaluate(t)
			if result.Verdict != task.VerdictCommitted {
				t.Fatalf("result=%+v", result)
			}
			if len(test.want) == 1 && answer != test.want[0] {
				t.Fatalf("answer=%q, want exactly %q", answer, test.want[0])
			}
			position := -1
			for _, text := range test.want {
				next := strings.Index(answer, text)
				if next <= position {
					t.Fatalf("answer %q does not hold %q in order", answer, test.want)
				}
				position = next
			}
			// Text that may have been an answer is never left out silently.
			if leftOut := name == "after text without a phase"; leftOut != reportsOmission(result, test.lines, unmarked) {
				t.Fatalf("diagnostics=%+v", result.Diagnostics)
			}
		})
	}
	result, answer := traceRun{revision: cxinteraction.Tolerant, lines: guided(finalMessage("item-1", second), returned, finalMessage("item-2", traceAnswer))}.evaluate(t)
	if result.Verdict != task.VerdictCommitted || answer != traceAnswer {
		t.Fatalf("recorded revision result=%+v answer=%q", result, answer)
	}
	requireTrace(t, traceRun{revision: cxinteraction.Tolerant, lines: guided(unmarked)}, task.VerdictRejected)
}
