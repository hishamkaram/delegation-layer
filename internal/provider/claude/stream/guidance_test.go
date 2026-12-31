package stream

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	clcontract "github.com/hishamkaram/delegation-layer/internal/provider/claude/contract"
	clsessionfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/sessionfixture"
	clstreamfixture "github.com/hishamkaram/delegation-layer/internal/provider/claude/internal/streamfixture"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

const (
	firstMessage  = "0a1b2c3d4e5f60718293a4b5c6d7e8f9"
	firstNative   = "0a1b2c3d-4e5f-6071-8293-a4b5c6d7e8f9"
	secondMessage = "ffeeddccbbaa99887766554433221100"
	secondNative  = "ffeeddcc-bbaa-9988-7766-554433221100"
	hookReason    = "a Claude hook blocked the message"

	handshakeLine = `{"type":"control_response","response":{"subtype":"success","request_id":"delegate-initialize","response":{}}}`

	toolUse      = `{"type":"assistant","session_id":"` + clsessionfixture.UUID + `","parent_tool_use_id":null,"message":{"content":[{"type":"tool_use","id":"tool-1","name":"Bash","input":{"command":"true"}}]}}`
	toolResult   = `{"type":"user","session_id":"` + clsessionfixture.UUID + `","parent_tool_use_id":null,"uuid":"c65a10e6-896c-4cde-918a-6bf0e7beff53","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tool-1","content":"done"}]}}`
	questionLine = `{"type":"control_request","request_id":"native-question","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","tool_use_id":"question-1","input":{"questions":[{"question":"Which?","header":"Pick","multiSelect":false,"options":[{"label":"A","description":"a"},{"label":"B","description":"b"}]}]}}}`
	questionEcho = `{"response":{"request_id":"native-question","response":{"behavior":"allow","updatedInput":{"answers":{"Which?":"A"},"questions":[{"question":"Which?","header":"Pick","options":[{"label":"A","description":"a"},{"label":"B","description":"b"}],"multiSelect":false}]}},"subtype":"success"},"type":"control_response"}`
	deniedLine   = `{"type":"control_request","request_id":"native-tool","request":{"subtype":"can_use_tool","tool_name":"Bash","tool_use_id":"tool-1","input":{"command":"true"}}}`
	deniedEcho   = `{"response":{"request_id":"native-tool","response":{"behavior":"deny","message":"no"},"subtype":"success"},"type":"control_response"}`
	questionDone = `{"type":"user","session_id":"` + clsessionfixture.UUID + `","parent_tool_use_id":null,"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"question-1","content":"A"}]}}`
)

// guidanceStep is one ordered event of a session: a record Claude printed, or
// a message Delegate sent. closes marks the record that must end the input.
type guidanceStep struct {
	line   string
	send   string
	closes bool
}

func printed(lines ...string) []guidanceStep {
	steps := make([]guidanceStep, len(lines))
	for index, line := range lines {
		steps[index].line = line
	}
	return steps
}

func sent(message string) []guidanceStep { return []guidanceStep{{send: message}} }

func closing(line string) []guidanceStep { return []guidanceStep{{line: line, closes: true}} }

func orderAnswer(count int) string {
	return fmt.Sprintf(`{"type":"control_response","response":{"subtype":"success","request_id":"delegate-order-%d","response":{"version":"2.1.358"}}}`, count)
}

func callerResult(attribution string) string {
	return clstreamfixture.AttributedResultLine("caller answer", attribution, 2, "0.1")
}

func guidanceResult(text string, index int, ids ...string) string {
	return clstreamfixture.AttributedResultLine(text, clstreamfixture.GuidanceAttribution(index, ids...), 1, "0.2")
}

func guidanceInit(mode string) string {
	return mutateLine(interactiveInitLine(mode), `"tools":["Read"`, `"tools":["AskUserQuestion","Read"`)
}

func framed(sections ...string) string {
	return "[delegate responses v1]\n" + strings.Join(sections, "")
}

type guidanceCase struct {
	name  string
	steps [][]guidanceStep
	// want is the published answer.
	want string
	// deliveries lists every final state in order as "message state reason".
	deliveries []string
	orders     int
}

func guidanceCases(mode string) []guidanceCase {
	start := printed(interactiveRunning, guidanceInit(mode), clstreamfixture.EchoLine(clstreamfixture.BriefID))
	brief := clstreamfixture.CallerAttribution(0, clstreamfixture.BriefID)
	wake := printed(interactiveRunning, guidanceInit(mode), interactiveAssistant("more"))
	caller := responseSection(0, "caller", "caller answer")
	return []guidanceCase{
		{
			name: "read inside a tool", want: "caller answer", orders: 1, deliveries: []string{firstMessage + " acknowledged "},
			steps: [][]guidanceStep{
				start, printed(toolUse), sent(firstMessage), printed(toolResult, clstreamfixture.EchoLine(firstNative), interactiveAssistant("text")),
				printed(callerResult(clstreamfixture.CallerAttribution(0, clstreamfixture.BriefID, firstNative)), interactiveIdle), closing(orderAnswer(1)),
			},
		},
		{
			name: "read after the final text", orders: 1, deliveries: []string{firstMessage + " acknowledged "},
			want: framed(caller, responseSection(1, "guidance", "guided answer")),
			steps: [][]guidanceStep{
				start, printed(interactiveAssistant("text")), sent(firstMessage), printed(callerResult(brief), interactiveIdle), wake,
				printed(orderAnswer(1), guidanceResult("guided answer", 1, firstNative)), closing(interactiveIdle),
			},
		},
		{
			name: "two messages answered together", orders: 1, deliveries: []string{firstMessage + " acknowledged ", secondMessage + " acknowledged "},
			want: framed(caller, responseSection(1, "guidance", "both")),
			steps: [][]guidanceStep{
				start, sent(firstMessage), sent(secondMessage), printed(callerResult(brief)), wake,
				printed(guidanceResult("both", 1, firstNative, secondNative), interactiveIdle), closing(orderAnswer(2)),
			},
		},
		{
			name: "two messages answered apart", orders: 1, deliveries: []string{firstMessage + " acknowledged ", secondMessage + " acknowledged "},
			want: framed(caller, responseSection(1, "guidance", "one"), responseSection(2, "guidance", "two")),
			steps: [][]guidanceStep{
				start, sent(firstMessage), sent(secondMessage), printed(callerResult(brief)), wake, printed(guidanceResult("one", 1, firstNative)), wake,
				printed(guidanceResult("two", 2, secondNative), interactiveIdle), closing(orderAnswer(2)),
			},
		},
		{
			name: "beside a background agent", orders: 1, deliveries: []string{firstMessage + " acknowledged "},
			want: framed(caller, responseSection(1, "guidance", "guided"), responseSection(2, "task-notification", "agent done")),
			steps: [][]guidanceStep{
				start, printed(interactiveAgent, callerResult(brief), interactiveIdle), sent(firstMessage), wake,
				printed(guidanceResult("guided", 1, firstNative), interactiveIdle, interactiveSettled), wake,
				printed(clstreamfixture.AttributedResultLine("agent done", clstreamfixture.NotificationAttribution(2), 1, "0.3"), interactiveIdle), closing(orderAnswer(1)),
			},
		},
		{
			name: "beside an open question", want: "caller answer", orders: 1, deliveries: []string{firstMessage + " acknowledged "},
			steps: [][]guidanceStep{
				start, printed(questionLine), sent(firstMessage), printed(questionEcho, questionDone, clstreamfixture.EchoLine(firstNative)),
				printed(callerResult(clstreamfixture.CallerAttribution(0, clstreamfixture.BriefID, firstNative)), interactiveIdle), closing(orderAnswer(1)),
			},
		},
		{
			name: "dropped by a hook without a trace", want: "caller answer", orders: 1,
			steps: [][]guidanceStep{start, printed(toolUse), sent(firstMessage), printed(toolResult, callerResult(brief), interactiveIdle), closing(orderAnswer(1))},
		},
		{
			name: "blocked by a hook with a result", want: "caller answer", orders: 1, deliveries: []string{firstMessage + " rejected " + hookReason},
			steps: [][]guidanceStep{
				start, sent(firstMessage), printed(callerResult(brief), interactiveRunning, guidanceInit(mode), clstreamfixture.BlockedGuidanceLine(1, firstNative), interactiveIdle),
				closing(orderAnswer(1)),
			},
		},
		{
			name: "blocked beside a waiting batch", orders: 1, deliveries: []string{firstMessage + " rejected " + hookReason},
			want: framed(caller, responseSection(3, "task-notification", "batch answer")),
			steps: [][]guidanceStep{
				start, sent(firstMessage), printed(callerResult(brief), guidanceInit(mode), clstreamfixture.AttributedResultLine("", clstreamfixture.NotificationAttribution(1), 0, "0.1")),
				printed(clstreamfixture.BlockedGuidanceLine(2, firstNative), interactiveIdle), wake,
				printed(clstreamfixture.AttributedResultLine("batch answer", clstreamfixture.NotificationAttribution(3), 1, "0.3"), interactiveIdle), closing(orderAnswer(1)),
			},
		},
		{
			name: "answered beside a waiting batch", orders: 1, deliveries: []string{firstMessage + " acknowledged "},
			want: framed(caller, responseSection(2, "guidance", "guided"), responseSection(3, "task-notification", "batch answer")),
			steps: [][]guidanceStep{
				start, sent(firstMessage), printed(callerResult(brief), guidanceInit(mode), clstreamfixture.AttributedResultLine("", clstreamfixture.NotificationAttribution(1), 0, "0.1")),
				printed(guidanceResult("guided", 2, firstNative), interactiveIdle), wake,
				printed(clstreamfixture.AttributedResultLine("batch answer", clstreamfixture.NotificationAttribution(3), 1, "0.3"), interactiveIdle), closing(orderAnswer(1)),
			},
		},
		{
			name: "read by the answer of a waiting batch", orders: 1, deliveries: []string{firstMessage + " acknowledged "},
			want: framed(caller, responseSection(2, "task-notification", "batch answer")),
			steps: [][]guidanceStep{
				start, sent(firstMessage), printed(callerResult(brief), guidanceInit(mode), clstreamfixture.AttributedResultLine("", clstreamfixture.NotificationAttribution(1), 0, "0.1")),
				printed(clstreamfixture.AttributedResultLine("batch answer", clstreamfixture.NotificationAttribution(2)+`,"user_message_uuids":["`+firstNative+`"]`, 1, "0.3"), interactiveIdle), closing(orderAnswer(1)),
			},
		},
		{
			name: "queued turn keeps the task open", orders: 1, deliveries: []string{firstMessage + " acknowledged "},
			want: framed(caller, responseSection(1, "guidance", "guided")),
			steps: [][]guidanceStep{
				start, sent(firstMessage), printed(mutateLine(callerResult(brief), `"queued_turn_count":0`, `"queued_turn_count":1`), interactiveIdle), wake,
				printed(guidanceResult("guided", 1, firstNative), interactiveIdle), closing(orderAnswer(1)),
			},
		},
		{
			name: "sent while the order answer is awaited", orders: 2, deliveries: []string{firstMessage + " acknowledged ", secondMessage + " acknowledged "},
			want: framed(caller, responseSection(1, "guidance", "late")),
			steps: [][]guidanceStep{
				start, sent(firstMessage), printed(clstreamfixture.EchoLine(firstNative), callerResult(brief), interactiveIdle), sent(secondMessage), printed(orderAnswer(1)), wake,
				printed(guidanceResult("late", 1, secondNative), interactiveIdle), closing(orderAnswer(2)),
			},
		},
		{
			name: "no guidance", want: "caller answer",
			steps: [][]guidanceStep{start, printed(callerResult(brief)), closing(interactiveIdle)},
		},
	}
}

// liveGuidanceInteraction is a session after the host handshake.
func liveGuidanceInteraction(t *testing.T, mode string) *claudeInteraction {
	t.Helper()
	p := newGuidanceInteraction(t, mode)
	receiveClaudeRecord(t, p, handshakeLine)
	return p
}

func newGuidanceInteraction(t *testing.T, mode string) *claudeInteraction {
	t.Helper()
	request := taskspec.TaskRecord{RootID: clsessionfixture.RootID, TaskID: clsessionfixture.TaskID, Mode: mode}
	protocol, err := NewInteraction(request, tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}, nil, clcontract.InteractionReference(mode))
	if err != nil {
		t.Fatal(err)
	}
	p, ok := protocol.(*claudeInteraction)
	if !ok {
		t.Fatal("wrong protocol")
	}
	return p
}

func steer(id string) taskinteraction.InteractionMessage {
	return taskinteraction.InteractionMessage{ID: id, TurnID: clsessionfixture.TaskID, Kind: "steer", Text: "mention 1874"}
}

// TestGuidanceTranscripts plays each session through the live protocol and the
// sealed interpreter: input ends exactly at the marked record, each message
// gets at most one final state, and replay publishes the stated answer.
func TestGuidanceTranscripts(t *testing.T) {
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		for _, tc := range guidanceCases(mode) {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				lines := playGuidance(t, liveGuidanceInteraction(t, mode), tc)
				replayed, answer := evaluateInteractiveTrace(t, newInteractionInterpreter(mode), lines)
				if replayed.Verdict != task.VerdictCommitted || answer != tc.want {
					t.Fatalf("replay=%+v answer=%q want %q", replayed, answer, tc.want)
				}
			})
		}
	}
}

// playGuidance plays one session live and returns every record Claude printed,
// from the handshake on.
func playGuidance(t *testing.T, p *claudeInteraction, tc guidanceCase) []string {
	t.Helper()
	lines := []string{handshakeLine}
	var deliveries []string
	orders := 0
	for _, step := range slices.Concat(tc.steps...) {
		if step.send != "" {
			if _, err := p.Encode(steer(step.send)); err != nil {
				t.Fatalf("send %s: %v", step.send, err)
			}
			continue
		}
		lines = append(lines, step.line)
		update := receiveClaudeRecord(t, p, step.line)
		if update.Done != step.closes {
			t.Fatalf("done=%v want %v after %s", update.Done, step.closes, step.line)
		}
		deliveries = append(deliveries, finalStates(update.Events)...)
		orders += len(update.Outbound)
	}
	if err := p.Complete(); err != nil || !slices.Equal(deliveries, tc.deliveries) || orders != tc.orders {
		t.Fatalf("complete=%v orders=%d deliveries=%q", err, orders, deliveries)
	}
	return lines
}

func finalStates(events []taskinteraction.InteractionEvent) []string {
	var states []string
	for _, event := range events {
		if event.Kind == "delivery" {
			states = append(states, event.Delivery.MessageID+" "+event.Delivery.State+" "+event.Delivery.Reason)
		}
	}
	return states
}

// TestGuidanceWithoutProofOfOrderStillCompletes covers a session that ends
// before it answers the order request: the settled turn is the whole rule.
func TestGuidanceWithoutProofOfOrderStillCompletes(t *testing.T) {
	p := liveGuidanceInteraction(t, clcontract.Mode)
	lines := []string{guidanceInit(clcontract.Mode), callerResult(clstreamfixture.CallerAttribution(0, clstreamfixture.BriefID)), interactiveIdle}
	receiveClaudeRecord(t, p, lines[0])
	if _, err := p.Encode(steer(firstMessage)); err != nil {
		t.Fatal(err)
	}
	receiveClaudeRecord(t, p, lines[1])
	if update := receiveClaudeRecord(t, p, lines[2]); update.Done || len(update.Outbound) != 1 || p.Complete() != nil {
		t.Fatalf("update=%+v complete=%v", update, p.Complete())
	}
	// Closed input takes no more messages.
	receiveClaudeRecord(t, p, orderAnswer(1))
	if _, err := p.Encode(steer(secondMessage)); err == nil {
		t.Fatal("a closed session accepted guidance")
	}
}

func TestOrderRequestIsSmallAndAcceptsAnError(t *testing.T) {
	p := liveGuidanceInteraction(t, clcontract.Mode)
	receiveClaudeRecord(t, p, guidanceInit(clcontract.Mode))
	if _, err := p.Encode(steer(firstMessage)); err != nil {
		t.Fatal(err)
	}
	receiveClaudeRecord(t, p, callerResult(clstreamfixture.CallerAttribution(0, clstreamfixture.BriefID)))
	update := receiveClaudeRecord(t, p, interactiveIdle)
	want := `{"request":{"subtype":"get_binary_version"},"request_id":"delegate-order-1","type":"control_request"}`
	if len(update.Outbound) != 1 || string(update.Outbound[0]) != want {
		t.Fatalf("order request=%q", update.Outbound)
	}
	if update = receiveClaudeRecord(t, p, `{"type":"control_response","response":{"subtype":"error","request_id":"delegate-order-1","error":"unsupported"}}`); !update.Done {
		t.Fatal("an error answer did not prove the order")
	}
}

func TestGuidanceFrameIsMarkedAsNotTypedByAPerson(t *testing.T) {
	p := liveGuidanceInteraction(t, clcontract.Mode)
	message := steer(firstMessage)
	message.Text = "line one\n$HOME \"quoted\""
	encoded, err := p.Encode(message)
	if err != nil {
		t.Fatal(err)
	}
	var frame map[string]any
	if err = json.Unmarshal(encoded, &frame); err != nil {
		t.Fatal(err)
	}
	content := "Guidance from \"unknown author\", sent through Delegate while you work. Delegate has not verified that a person wrote it.\n\n" + message.Text
	body, ok := frame["message"].(map[string]any)
	if !ok || body["role"] != "user" || body["content"] != content {
		t.Fatalf("message=%v", frame["message"])
	}
	if _, origin := frame["origin"]; origin || frame["type"] != "user" || frame["uuid"] != firstNative || frame["session_id"] != clsessionfixture.UUID || frame["isSynthetic"] != true || frame["client_composed"] != true || frame["parent_tool_use_id"] != nil {
		t.Fatalf("frame=%v", frame)
	}
}

// guidanceFaults are records that no valid session prints. Each must reject
// the live stream or the sealed one, never publish an answer.
func guidanceFaults(mode string) map[string][]string {
	brief := callerResult(clstreamfixture.CallerAttribution(0, clstreamfixture.BriefID))
	guided := guidanceResult("guided", 1, firstNative)
	after := func(line string) []string {
		return []string{guidanceInit(mode), brief, guidanceInit(mode), line, interactiveIdle}
	}
	return map[string][]string{
		"later result names no message":   after(mutateLine(guided, `["`+firstNative+`"]`, `[]`)),
		"later result with a subkind":     after(mutateLine(guided, `{"kind":"unclassified"}`, `{"kind":"unclassified","subkind":"x"}`)),
		"later result of another origin":  after(mutateLine(guided, `"kind":"unclassified"`, `"kind":"scheduler"`)),
		"message list is not an array":    after(mutateLine(guided, `["`+firstNative+`"]`, `"`+firstNative+`"`)),
		"message identity is a number":    after(mutateLine(guided, `["`+firstNative+`"]`, `[7]`)),
		"later result skips an index":     after(mutateLine(guided, `"result_index":1`, `"result_index":2`)),
		"guidance turn without a result":  {guidanceInit(mode), brief, guidanceInit(mode), interactiveAssistant("more"), interactiveIdle},
		"waiting batch never answered":    {guidanceInit(mode), brief, guidanceInit(mode), clstreamfixture.AttributedResultLine("", clstreamfixture.NotificationAttribution(1), 0, "0.1"), guidanceResult("guided", 2, firstNative), interactiveIdle},
		"queued turn never runs":          {guidanceInit(mode), mutateLine(brief, `"queued_turn_count":0`, `"queued_turn_count":1`), interactiveIdle},
		"echo flag is not a boolean":      {guidanceInit(mode), mutateLine(clstreamfixture.EchoLine(firstNative), `"isReplay":true`, `"isReplay":"yes"`), brief, interactiveIdle},
		"echo of another session":         {guidanceInit(mode), mutateLine(clstreamfixture.EchoLine(firstNative), clsessionfixture.UUID, "123e4567-e89b-12d3-a456-426614174001"), brief, interactiveIdle},
		"session state was never stated":  {guidanceInit(mode), brief},
		"session was still running":       {guidanceInit(mode), brief, interactiveIdle, interactiveRunning},
		"blocked message with a turn":     after(mutateLine(clstreamfixture.BlockedGuidanceLine(1, firstNative), `"stop_reason":null`, `"stop_reason":"interrupted"`)),
		"guidance answer stopped by size": after(mutateLine(guided, `"stop_reason":"end_turn"`, `"stop_reason":"max_tokens"`)),
	}
}

func TestMalformedOrUnsettledGuidanceNeverPublishes(t *testing.T) {
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		for name, lines := range guidanceFaults(mode) {
			got, answer := evaluateInteractiveTrace(t, newInteractionInterpreter(mode), lines)
			if got.Verdict != task.VerdictRejected || answer != "" {
				t.Errorf("%s/%s: %+v answer=%q", mode, name, got, answer)
			}
		}
	}
}

// TestUnsettledSessionKeepsItsInputOpen plays the faults that leave work open:
// the live protocol must not end the input or accept the session as complete.
func TestUnsettledSessionKeepsItsInputOpen(t *testing.T) {
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		faults := guidanceFaults(mode)
		for _, name := range []string{"guidance turn without a result", "queued turn never runs", "session state was never stated", "waiting batch never answered"} {
			p := liveGuidanceInteraction(t, mode)
			if len(faults[name]) == 0 {
				t.Fatalf("no fault named %q", name)
			}
			for _, line := range faults[name] {
				if receiveClaudeRecord(t, p, line).Done {
					t.Errorf("%s/%s: input ended", mode, name)
				}
			}
			if p.Complete() == nil {
				t.Errorf("%s/%s: accepted as complete", mode, name)
			}
		}
	}
}

// TestNullMessageListMeansNone keeps the initial answer when Claude states no
// message identities, and still refuses a later answer without one.
func TestNullMessageListMeansNone(t *testing.T) {
	mode := clcontract.Mode
	brief := callerResult(clstreamfixture.CallerAttribution(0, clstreamfixture.BriefID))
	null := mutateLine(brief, `["`+clstreamfixture.BriefID+`"]`, "null")
	got, answer := evaluateInteractiveTrace(t, newInteractionInterpreter(mode), []string{guidanceInit(mode), null, interactiveIdle})
	if got.Verdict != task.VerdictCommitted || answer != "caller answer" {
		t.Errorf("initial answer: %+v answer=%q", got, answer)
	}
	later := mutateLine(guidanceResult("guided", 1, firstNative), `["`+firstNative+`"]`, "null")
	got, answer = evaluateInteractiveTrace(t, newInteractionInterpreter(mode), []string{guidanceInit(mode), brief, guidanceInit(mode), later, interactiveIdle})
	if got.Verdict != task.VerdictRejected || answer != "" {
		t.Errorf("later answer: %+v answer=%q", got, answer)
	}
}

// TestRetainedRevisionKeepsRefusingGuidance proves interactive-v8 replays as
// recorded: it neither accepts a message nor its answer or echo.
func TestRetainedRevisionKeepsRefusingGuidance(t *testing.T) {
	for _, mode := range []string{clcontract.Mode, clcontract.WorkspaceWriteMode} {
		v8 := newAuthenticationInteractionInterpreter(mode)
		brief := callerResult(clstreamfixture.CallerAttribution(0, clstreamfixture.BriefID))
		for name, lines := range map[string][]string{
			"answer": {guidanceInit(mode), brief, guidanceInit(mode), guidanceResult("guided", 1, firstNative), interactiveIdle},
			"echo":   {guidanceInit(mode), clstreamfixture.EchoLine(firstNative), brief, interactiveIdle},
			"queued": {guidanceInit(mode), mutateLine(brief, `"queued_turn_count":0`, `"queued_turn_count":1`), interactiveIdle},
		} {
			if got, answer := evaluateInteractiveTrace(t, v8, lines); got.Verdict != task.VerdictRejected || answer != "" {
				t.Errorf("%s/%s: %+v answer=%q", mode, name, got, answer)
			}
		}
		request := taskspec.TaskRecord{RootID: clsessionfixture.RootID, TaskID: clsessionfixture.TaskID, Mode: mode}
		live, err := NewInteraction(request, tasksession.SessionExpectation{Required: true, ID: clsessionfixture.UUID}, nil, v8.Reference())
		if err != nil {
			t.Fatal(err)
		}
		if _, err = live.Encode(steer(firstMessage)); err == nil {
			t.Fatalf("%s: interactive-v8 accepted guidance", mode)
		}
		frozen, ok := live.(*claudeInteraction)
		if !ok {
			t.Fatal("wrong protocol")
		}
		receiveClaudeRecord(t, frozen, handshakeLine)
		if _, err = frozen.ReceiveRecord(providerjson.Value{Reader: strings.NewReader(questionEcho), End: int64(len(questionEcho))}); err == nil {
			t.Fatalf("%s: interactive-v8 accepted the echo of a host reply", mode)
		}
	}
}

// TestEchoOfAHostReplyHasNoEffect covers the copies that Claude prints of the
// replies Delegate wrote. Only the answer to Delegate's own request counts.
func TestEchoOfAHostReplyHasNoEffect(t *testing.T) {
	p := liveGuidanceInteraction(t, clcontract.Mode)
	receiveClaudeRecord(t, p, guidanceInit(clcontract.Mode))
	receiveClaudeRecord(t, p, deniedLine)
	receiveClaudeRecord(t, p, questionLine)
	longest := mutateLine(deniedEcho, "native-tool", strings.Repeat("n", 256))
	for _, echo := range []string{deniedEcho, questionEcho, longest} {
		if update := receiveClaudeRecord(t, p, echo); len(update.Events) != 0 || len(update.Outbound) != 0 || update.Done {
			t.Errorf("echo %s: %+v", echo, update)
		}
	}
	if len(p.pending) != 1 {
		t.Errorf("an echo settled the question: %d pending", len(p.pending))
	}

	fresh := newGuidanceInteraction(t, clcontract.Mode)
	for name, line := range map[string]string{
		"another request":  deniedEcho,
		"no request":       `{"type":"control_response","response":{"subtype":"success"}}`,
		"failed handshake": `{"type":"control_response","response":{"subtype":"error","request_id":"delegate-initialize","error":"no"}}`,
	} {
		if _, err := fresh.ReceiveRecord(providerjson.Value{Reader: strings.NewReader(line), End: int64(len(line))}); err == nil {
			t.Errorf("%s was accepted before the handshake", name)
		}
	}
}

// TestQuestionNeedsTheQuestionTool denies a question only when Claude states a
// tool list without the question tool; unusable tool data changes nothing.
func TestQuestionNeedsTheQuestionTool(t *testing.T) {
	listed := guidanceInit(clcontract.Mode)
	tools := `"tools":["AskUserQuestion","Read","Glob","Grep"]`
	for name, tc := range map[string]struct {
		init   string
		denied bool
	}{
		"listed":     {listed, false},
		"not listed": {mutateLine(listed, tools, `"tools":["Read"]`), true},
		"no tools":   {mutateLine(listed, tools, `"tools":[]`), true},
		"missing":    {mutateLine(listed, tools+",", ""), false},
		"malformed":  {mutateLine(listed, tools, `"tools":"none"`), false},
		"mixed list": {mutateLine(listed, tools, `"tools":["Read",7]`), false},
	} {
		p := liveGuidanceInteraction(t, clcontract.Mode)
		receiveClaudeRecord(t, p, tc.init)
		update, err := p.ReceiveRecord(providerjson.Value{Reader: strings.NewReader(questionLine), End: int64(len(questionLine))})
		denied := len(update.Outbound) == 1 && strings.Contains(string(update.Outbound[0]), `"behavior":"deny"`) && len(update.Events) == 0
		asked := len(update.Outbound) == 0 && len(update.Events) == 1 && update.Events[0].Kind == "request"
		if err != nil || denied != tc.denied || asked == tc.denied {
			t.Errorf("%s: update=%+v err=%v", name, update, err)
		}
	}
}
