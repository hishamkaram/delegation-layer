package acp

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	opconfig "github.com/hishamkaram/delegation-layer/internal/config"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/provider/acp/elicitation/pending"
	acpwire "github.com/hishamkaram/delegation-layer/internal/provider/acp/wire"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/steering"
	ocwire "github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp/wire"
	ocfixture "github.com/hishamkaram/delegation-layer/internal/provider/opencode/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/exitrecord"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
)

// The question and guidance frames below keep the shapes recorded from
// OpenCode 2.6.6. Only the identifiers and texts are fixtures.

const (
	acpPromptRequired = `"result":{"outcome":"promptRequired","reason":"noRunningTurn"}`
	acpInjected       = `"result":{"outcome":"injected"}`
	// acpColor is a single choice with OpenCode's own typed-answer field.
	acpColor = `"q0":{"type":"string","title":"Color","description":"Choose a color","oneOf":[{"const":"Blue","title":"Blue","description":"Calm"},{"const":"Green","title":"Green","description":"Fresh"}]},"q0_custom":{"type":"string","title":"Color (other)","description":"Type your own answer"}`
	acpFruit = `"q1":{"type":"array","title":"Fruit","description":"Choose fruit","items":{"anyOf":[{"const":"Apple","title":"Apple"},{"const":"Pear","title":"Pear"}]}},"q1_custom":{"type":"string","title":"Fruit (other)","description":"Type your own answer"}`
)

func messageID(n int) string { return fmt.Sprintf("%032x", n) }

func acpAsk(id int, properties string) string { return acpAskRequired(id, properties, "[]") }

func acpAskRequired(id int, properties, required string) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"elicitation/create","params":{"mode":"form","sessionId":%s,"toolCallId":"call_q","message":"Questions","requestedSchema":{"type":"object","properties":{%s},"required":%s}}}`, id, acpQuote(acpRootSession), properties, required)
}

func acpSteered(id, answer string) string {
	return `{"jsonrpc":"2.0","id":` + acpQuote("delegate-steer-"+id) + `,` + answer + `}`
}

func acpWithdraw(id string) string {
	return `{"jsonrpc":"2.0","method":"$/cancel_request","params":{"requestId":` + id + `}}`
}

// steerable is an exchange's stream whose initialize result carries meta.
func steerable(lines []string, meta string) []string {
	lines = slices.Clone(lines)
	lines[0] = strings.TrimSuffix(lines[0], "}}") + `,"_meta":` + meta + `}}`
	return lines
}

const acpSteeringMeta = `{"steering":{"supported":true}}`

// userDriver feeds a live interactive protocol and applies every event to the
// journal state, which refuses an event the real runner could not record.
type userDriver struct {
	t        *testing.T
	protocol exectransport.InteractionProtocol
	state    taskinteraction.InteractionState
	frames   []string
	promptID int
}

func newUserDriver(t *testing.T, meta string) *userDriver {
	t.Helper()
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	request := ocfixture.ProfileRequest(exchange.mode)
	request.RequestedConfig = exchange.config()
	protocol, err := NewInteraction(request, tasksession.SessionExpectation{}, func(tasksession.SessionIdentity) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	driver := &userDriver{t: t, protocol: protocol}
	frames, err := protocol.Start([]byte(acpTestBrief))
	if err != nil {
		t.Fatal(err)
	}
	driver.apply(exectransport.InteractionUpdate{Outbound: frames})
	setup, promptID := exchange.setup()
	driver.promptID = promptID
	driver.mustFeed(steerable(setup, meta)...)
	return driver
}

func (d *userDriver) apply(update exectransport.InteractionUpdate) {
	d.t.Helper()
	for _, frame := range update.Outbound {
		d.frames = append(d.frames, string(frame))
	}
	d.record(update.Events...)
}

func (d *userDriver) record(events ...taskinteraction.InteractionEvent) {
	d.t.Helper()
	for _, event := range events {
		event.Sequence = d.state.Cursor + 1
		if event.Kind == "ready" {
			event.Capabilities.Version = taskinteraction.CurrentVersion
		}
		if err := taskinteraction.ApplyInteractionEvent(&d.state, event); err != nil {
			d.t.Fatalf("journal refused %+v: %v", event, err)
		}
	}
}

func (d *userDriver) feed(lines ...string) error {
	d.t.Helper()
	for _, line := range lines {
		update, err := d.protocol.Receive([]byte(line))
		if err != nil {
			return err
		}
		d.apply(update)
	}
	return nil
}

func (d *userDriver) mustFeed(lines ...string) {
	d.t.Helper()
	if err := d.feed(lines...); err != nil {
		d.t.Fatal(err)
	}
}

// send submits message as the inbox does and returns the native frame.
func (d *userDriver) send(message taskinteraction.InteractionMessage) (string, error) {
	d.t.Helper()
	message.TurnID = ocfixture.TaskID
	if err := taskinteraction.ValidateInteractionMessage(message, d.state); err != nil {
		d.t.Fatalf("inbox refused %+v: %v", message, err)
	}
	d.record(taskinteraction.InteractionEvent{Kind: "message", Message: &message})
	frame, err := d.protocol.Encode(message)
	return string(frame), err
}

func (d *userDriver) mustSend(message taskinteraction.InteractionMessage) string {
	d.t.Helper()
	frame, err := d.send(message)
	if err != nil {
		d.t.Fatal(err)
	}
	return frame
}

// observer returns the protocol's own record of written answers.
func (d *userDriver) observer() exectransport.WrittenObserver {
	d.t.Helper()
	observer, observes := d.protocol.(exectransport.WrittenObserver)
	if !observes {
		d.t.Fatal("the protocol cannot end an answered question")
	}
	return observer
}

// written records the delivery the runner journals once a frame is written.
func (d *userDriver) written(id string) {
	d.t.Helper()
	for _, state := range []string{"unknown", "sent"} {
		d.record(taskinteraction.InteractionEvent{Kind: "delivery", Delivery: &taskinteraction.InteractionDelivery{MessageID: id, State: state}})
	}
	d.record(d.observer().Written(id)...)
}

func (d *userDriver) question() taskinteraction.InteractionRequest {
	d.t.Helper()
	if len(d.state.PendingRequests) != 1 {
		d.t.Fatalf("%d questions wait, want 1", len(d.state.PendingRequests))
	}
	return d.state.PendingRequests[0]
}

func (d *userDriver) last() string { return d.frames[len(d.frames)-1] }

func TestInteractiveTaskIsReadyWithItsPrompt(t *testing.T) {
	for name, test := range map[string]struct {
		meta string
		want bool
	}{
		"offered":       {acpSteeringMeta, true},
		"refused":       {`{"steering":{"supported":false}}`, false},
		"no flag":       {`{"steering":{}}`, false},
		"not a flag":    {`{"steering":{"supported":"true"}}`, false},
		"not an object": {`{"steering":[]}`, false},
		"missing":       {`{}`, false},
		"no metadata":   {`null`, false},
	} {
		t.Run(name, func(t *testing.T) {
			driver := newUserDriver(t, test.meta)
			got := driver.state.Capabilities
			if driver.state.TurnID != ocfixture.TaskID || !got.Clarification || got.Steering != test.want || !slices.Equal(got.SupportedModes, []string{opconfig.ModeReadOnly}) {
				t.Fatalf("ready turn=%q capabilities=%+v, want steering=%t", driver.state.TurnID, got, test.want)
			}
			if !strings.Contains(driver.last(), `"method":"session/prompt"`) {
				t.Fatalf("ready came before the prompt: %s", driver.last())
			}
			if want := `"clientCapabilities":{"fs":{"readTextFile":false,"writeTextFile":false},"terminal":false,"elicitation":{"form":{}}}`; !strings.Contains(driver.frames[0], want) {
				t.Fatalf("initialize %s, want %s", driver.frames[0], want)
			}
			if !test.want {
				_, err := driver.protocol.Encode(taskinteraction.InteractionMessage{ID: messageID(1), Kind: "steer", TurnID: ocfixture.TaskID, Text: "hi"})
				if !errors.Is(err, taskinteraction.ErrInteractionUnavailable) {
					t.Fatalf("guidance without the offer: %v", err)
				}
			}
		})
	}
}

func TestGuidanceIsSentAsLiteralText(t *testing.T) {
	driver := newUserDriver(t, acpSteeringMeta)
	const text = "/init <b> & \"quotes\"\n"
	want := `{"jsonrpc":"2.0","id":"delegate-steer-` + messageID(1) + `","method":"_session/steering","params":{"sessionId":` + acpQuote(acpRootSession) +
		`,"prompt":[{"type":"text","text":` + acpQuote(ocwire.GuidanceHeader) + `},{"type":"text","text":` + acpQuote(text) + `}]}}`
	if got := driver.mustSend(taskinteraction.InteractionMessage{ID: messageID(1), Kind: "steer", Text: text}); got != want {
		t.Fatalf("frame\n got %s\nwant %s", got, want)
	}
}

// A guidance response only ever changes that message, never the turn.
func TestGuidanceResponseDecidesOnlyItsMessage(t *testing.T) {
	for name, test := range map[string]struct{ answer, state string }{
		"accepted":        {acpInjected, "sent"},
		"no running turn": {acpPromptRequired, "rejected"},
		"error":           {`"error":{"code":-32603,"message":"PRIVATE-CANARY"}`, "rejected"},
		"unknown outcome": {`"result":{"outcome":"queued"}`, "sent"},
		"no outcome":      {`"result":{}`, "sent"},
	} {
		t.Run(name, func(t *testing.T) {
			driver := newUserDriver(t, acpSteeringMeta)
			driver.mustSend(taskinteraction.InteractionMessage{ID: messageID(1), Kind: "steer", Text: "hi"})
			driver.written(messageID(1))
			driver.mustFeed(acpSteered(messageID(1), test.answer), acpText(`"A"`, "x"), acpPromptResult(driver.promptID, "end_turn"))
			delivery := driver.state.Deliveries[0]
			if delivery.State != test.state || strings.Contains(delivery.Reason, "PRIVATE") || (test.state == "rejected") != (delivery.Reason != "") {
				t.Fatalf("delivery %+v, want %s", delivery, test.state)
			}
			if err := driver.protocol.Complete(); err != nil {
				t.Fatalf("the turn failed: %v", err)
			}
		})
	}
}

func TestGuidanceResponseMustAnswerOneSentMessage(t *testing.T) {
	sent := acpSteered(messageID(1), acpInjected)
	for name, lines := range map[string][]string{
		"repeated":          {sent, sent},
		"never sent":        {acpSteered(messageID(2), acpInjected)},
		"foreign string ID": {`{"jsonrpc":"2.0","id":"other","result":{}}`},
		"not a message ID":  {acpSteered("1", acpInjected)},
	} {
		driver := newUserDriver(t, acpSteeringMeta)
		driver.mustSend(taskinteraction.InteractionMessage{ID: messageID(1), Kind: "steer", Text: "hi"})
		if err := driver.feed(lines...); !errors.Is(err, acpwire.ErrProtocol) {
			t.Errorf("%s: error %v", name, err)
		}
	}
	driver := newUserDriver(t, acpSteeringMeta)
	driver.mustSend(taskinteraction.InteractionMessage{ID: messageID(1), Kind: "steer", Text: "hi"})
	driver.mustFeed(acpText(`"A"`, "x"), acpPromptResult(driver.promptID, "end_turn"))
	frames := len(driver.frames)
	driver.mustFeed(acpSteered(messageID(1), acpPromptRequired))
	if len(driver.frames) != frames || driver.state.Deliveries[0].State == "rejected" {
		t.Fatal("a response after the turn changed something")
	}
	if _, err := driver.protocol.Encode(taskinteraction.InteractionMessage{ID: messageID(2), Kind: "steer", TurnID: ocfixture.TaskID, Text: "late"}); !errors.Is(err, taskinteraction.ErrInteractionClosed) {
		t.Fatalf("guidance after the turn: %v", err)
	}
}

func TestGuidanceIsBoundedWithoutFailingTheTask(t *testing.T) {
	driver := newUserDriver(t, acpSteeringMeta)
	steer := func(n int) error {
		_, err := driver.protocol.Encode(taskinteraction.InteractionMessage{ID: messageID(n), Kind: "steer", TurnID: ocfixture.TaskID, Text: "hi"})
		return err
	}
	for n := range steering.Limit {
		if err := steer(n); err != nil {
			t.Fatal(err)
		}
	}
	if err := steer(steering.Limit); !errors.Is(err, taskinteraction.ErrInteractionUnavailable) {
		t.Fatalf("message past the limit: %v", err)
	}
	driver.mustFeed(acpText(`"A"`, "x"), acpPromptResult(driver.promptID, "end_turn"))
	if err := driver.protocol.Complete(); err != nil {
		t.Fatal(err)
	}
}

func TestQuestionReplyCarriesOneNativeResponse(t *testing.T) {
	both := acpColor + "," + acpFruit
	for name, test := range map[string]struct {
		properties, action string
		answers            map[string][]string
		want               string
	}{
		"one choice":             {acpColor, "", map[string][]string{"q0": {"Green"}}, `{"action":"accept","content":{"q0":"Green"}}`},
		"typed instead":          {acpColor, "", map[string][]string{"q0": {"Purple"}}, `{"action":"accept","content":{"q0_custom":"Purple"}}`},
		"several choices":        {acpFruit, "", map[string][]string{"q1": {"Apple", "Pear"}}, `{"action":"accept","content":{"q1":["Apple","Pear"]}}`},
		"several and typed":      {acpFruit, "", map[string][]string{"q1": {"Fig", "Apple", "Kiwi"}}, `{"action":"accept","content":{"q1":["Apple"],"q1_custom":"Fig, Kiwi"}}`},
		"one of two questions":   {both, "", map[string][]string{"q1": {"Pear"}}, `{"action":"accept","content":{"q1":["Pear"]}}`},
		"every question skipped": {both, "", nil, `{"action":"accept","content":{}}`},
		"declined":               {acpColor, "decline", nil, `{"action":"decline"}`},
		"cancelled":              {acpColor, "cancel", nil, `{"action":"cancel"}`},
	} {
		t.Run(name, func(t *testing.T) {
			driver := newUserDriver(t, acpSteeringMeta)
			driver.mustFeed(acpAsk(0, test.properties))
			question := driver.question()
			if !question.Dismissible || !question.Blocking || len(question.Questions) != strings.Count(test.properties, "_custom") {
				t.Fatalf("question %+v", question)
			}
			reply := taskinteraction.InteractionMessage{ID: messageID(1), Kind: "reply", RequestID: question.ID, Action: test.action, Answers: test.answers}
			if got, want := driver.mustSend(reply), `{"jsonrpc":"2.0","id":0,"result":`+test.want+`}`; got != want {
				t.Fatalf("frame\n got %s\nwant %s", got, want)
			}
			if len(driver.state.PendingRequests) != 1 {
				t.Fatal("the question ended before its answer was written")
			}
			driver.written(messageID(1))
			if len(driver.state.PendingRequests) != 0 {
				t.Fatal("the answered question still waits")
			}
		})
	}
}

// Only OpenCode's own pair is one question. Anything close to it stays two.
func TestSimilarFieldsStaySeparateQuestions(t *testing.T) {
	for name, properties := range map[string]string{
		"other title":     strings.Replace(acpColor, "Color (other)", "Shade", 1),
		"other name":      strings.Replace(acpColor, "q0_custom", "q0_typed", 1),
		"second has list": strings.Replace(acpColor, `"q0_custom":{"type":"string"`, `"q0_custom":{"type":"string","enum":["x"]`, 1),
		"first has limit": strings.Replace(acpFruit, `"items"`, `"maxItems":1,"items"`, 1),
		"first required":  acpColor,
		"second required": acpColor,
	} {
		required, named := map[string]string{"first required": `["q0"]`, "second required": `["q0_custom"]`}[name]
		if !named {
			required = "[]"
		}
		driver := newUserDriver(t, acpSteeringMeta)
		driver.mustFeed(acpAskRequired(0, properties, required))
		if got := len(driver.question().Questions); got != 2 {
			t.Errorf("%s: %d questions, want 2", name, got)
		}
	}
}

func TestQuestionThatCannotBeShownIsRefused(t *testing.T) {
	const declined = `"result":{"action":"decline"}`
	outside := strings.Replace(acpAsk(0, acpColor), `"sessionId":`+acpQuote(acpRootSession)+`,`, "", 1)
	for name, test := range map[string]struct{ line, want string }{
		"unknown field": {acpAsk(0, `"q0":{"type":"number"}`), declined},
		"empty form":    {acpAsk(0, ``), declined},
		"no session":    {outside, declined},
		"other mode":    {strings.Replace(acpAsk(0, acpColor), `"form"`, `"url"`, 1), `"error":{"code":-32602,`},
		"mode first":    {strings.Replace(outside, `"form"`, `"url"`, 1), `"error":{"code":-32602,`},
	} {
		t.Run(name, func(t *testing.T) {
			driver := newUserDriver(t, acpSteeringMeta)
			driver.mustFeed(test.line)
			if !strings.HasPrefix(driver.last(), `{"jsonrpc":"2.0","id":0,`+test.want) || len(driver.state.PendingRequests) != 0 {
				t.Fatalf("answered %s with %d questions waiting", driver.last(), len(driver.state.PendingRequests))
			}
		})
	}
}

// A replay cannot see which questions still wait, so the live run never decides
// alone to decline one. The seal then carries this fault into the replay.
func TestTooManyWaitingQuestionsAreAFault(t *testing.T) {
	driver := newUserDriver(t, acpSteeringMeta)
	for id := range pending.Limit {
		driver.mustFeed(acpAsk(id, acpColor))
	}
	frames := len(driver.frames)
	fault := driver.feed(acpAsk(pending.Limit, acpColor))
	if !errors.Is(fault, taskinteraction.ErrInteractionConflict) || len(driver.frames) != frames {
		t.Fatalf("question past the limit: %v, %d new frames", fault, len(driver.frames)-frames)
	}
	var questions []string
	for id := range pending.Limit + 1 {
		questions = append(questions, acpAsk(id, acpColor))
	}
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	lines := exchange.stream("end_turn", append(questions, acpText(`"A"`, "done"))...)
	result := evaluateSealed(t, exchange, acpSelectGuided, lines, func(seal *exitrecord.ProviderExitRecord) {
		seal.Error = exectransport.InteractionFault(fault)
	})
	if result.Verdict != task.VerdictRejected {
		t.Fatalf("replay of the failed run: %q", result.Verdict)
	}
}

func TestRecordFaultDoesNotBlameOpenCode(t *testing.T) {
	exchange := acpExchange{mode: opconfig.ModeReadOnly}
	lines := exchange.stream("end_turn", acpText(`"A"`, "done"))
	result := evaluateSealed(t, exchange, acpSelectGuided, lines, func(seal *exitrecord.ProviderExitRecord) {
		seal.Error = exectransport.InteractionFault(&exectransport.RecordFaultError{Cause: errors.New("lock acquisition busy")})
	})
	if result.Verdict != task.VerdictRejected || len(result.Diagnostics) == 0 || result.Diagnostics[0].Code != "interaction_record_failed" {
		t.Fatalf("replay: %+v", result)
	}
}

func TestAnsweredQuestionIDCanBeAskedAgain(t *testing.T) {
	driver := newUserDriver(t, acpSteeringMeta)
	driver.mustFeed(acpAsk(0, acpColor))
	driver.mustSend(taskinteraction.InteractionMessage{ID: messageID(1), Kind: "reply", RequestID: driver.question().ID, Answers: map[string][]string{"q0": {"Blue"}}})
	driver.mustFeed(acpAsk(0, acpFruit))
	if question := driver.question(); question.Questions[0].ID != "q1" {
		t.Fatalf("waiting question %+v", question)
	}
	if events := driver.observer().Written(messageID(1)); len(events) != 0 {
		t.Fatalf("the first answer ended the second question: %+v", events)
	}
}

func TestQuestionOfAnotherSessionIsAFault(t *testing.T) {
	driver := newUserDriver(t, acpSteeringMeta)
	if err := driver.feed(strings.ReplaceAll(acpAsk(0, acpColor), acpRootSession, "ses_other")); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("error %v", err)
	}
	driver = newUserDriver(t, acpSteeringMeta)
	if err := driver.feed(acpAsk(0, acpColor), acpAsk(0, acpColor)); !errors.Is(err, taskinteraction.ErrInteractionConflict) {
		t.Fatalf("repeated request ID: %v", err)
	}
}

// OpenCode gets one response and the person sees the question end once,
// whenever the withdrawal arrives.
func TestWithdrawnQuestionEndsOnce(t *testing.T) {
	const cancelled = `{"jsonrpc":"2.0","id":0,"error":{"code":-32800,`
	reply := func(driver *userDriver) {
		driver.mustSend(taskinteraction.InteractionMessage{ID: messageID(1), Kind: "reply", RequestID: driver.question().ID, Answers: map[string][]string{"q0": {"Blue"}}})
	}
	for name, test := range map[string]struct {
		before func(*userDriver)
		sent   bool
	}{
		"before a reply": {func(*userDriver) {}, true},
		"during a reply": {reply, false},
		"after a reply":  {func(driver *userDriver) { reply(driver); driver.written(messageID(1)) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			driver := newUserDriver(t, acpSteeringMeta)
			driver.mustFeed(acpAsk(0, acpColor))
			test.before(driver)
			frames := len(driver.frames)
			driver.mustFeed(acpWithdraw("0"), acpWithdraw("0"), acpWithdraw(`"never asked"`))
			if name == "during a reply" {
				driver.written(messageID(1))
			}
			if again := driver.observer().Written(messageID(1)); len(again) != 0 {
				t.Fatalf("the question ended again: %+v", again)
			}
			if len(driver.state.PendingRequests) != 0 {
				t.Fatal("the withdrawn question still waits")
			}
			if got := driver.frames[frames:]; test.sent != (len(got) == 1 && strings.HasPrefix(got[0], cancelled)) || (!test.sent && len(got) != 0) {
				t.Fatalf("responses to the withdrawal: %q", got)
			}
		})
	}
	driver := newUserDriver(t, acpSteeringMeta)
	if err := driver.feed(`{"jsonrpc":"2.0","method":"$/cancel_request","params":{}}`); !errors.Is(err, acpwire.ErrProtocol) {
		t.Fatalf("withdrawal without a request: %v", err)
	}
}

// An ordinary task offers no questions, so OpenCode's request stays unknown and
// a string response ID stays a fault.
func TestOrdinaryTaskHasNoUserChannel(t *testing.T) {
	driver, _ := promptOpen(t, acpExchange{mode: opconfig.ModeReadOnly})
	driver.mustFeed(acpAsk(0, acpColor), acpWithdraw("0"))
	if !strings.Contains(driver.last(), `"code":-32601`) || strings.Contains(driver.frames[0], "elicitation") {
		t.Fatalf("answered %s after %s", driver.last(), driver.frames[0])
	}
	if err := driver.feed(acpSteered(messageID(1), acpInjected)); !errors.Is(err, acpwire.ErrProtocol) {
		t.Fatalf("guidance response: %v", err)
	}
	if !json.Valid([]byte(driver.last())) {
		t.Fatal("invalid frame")
	}
}
