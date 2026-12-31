package acp

import (
	"errors"
	"slices"
	"strings"
	"testing"

	agycontract "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/contract"
	agyfixture "github.com/hishamkaram/delegation-layer/internal/provider/antigravity/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

const (
	readOnly = agycontract.ModeReadOnly
	write    = agycontract.ModeWorkspaceWrite
	session  = agyfixture.Conversation
)

var firstSteer, secondSteer = strings.Repeat("1", 32), strings.Repeat("2", 32)

// words joins the text that the recorded messages carry.
func words(steps []step) string {
	var text strings.Builder
	for _, one := range steps {
		if _, after, found := strings.Cut(string(one.Agy), `"agent_message_chunk"`); found {
			var value string
			_, quoted, _ := strings.Cut(after, `"text":"`)
			quoted, _, _ = strings.Cut(quoted, `"},"messageId"`)
			mustUnmarshal(`"`+quoted+`"`, &value)
			text.WriteString(value)
		}
	}
	return text.String()
}

func TestRecordedConversations(t *testing.T) {
	const header, section = "[delegate responses v1]\n", "[delegate response result_index="
	joined := func(caller, guidance string) string {
		return header + section + "0 origin=caller bytes=" + size(caller) + "]\n" + caller + "\n" + section + "1 origin=guidance bytes=" + size(guidance) + "]\n" + guidance + "\n"
	}
	inText := recorded(t, "guidance/while_answering")
	twoInText := recorded(t, "guidance/twice")
	for name, test := range map[string]struct {
		steps  []step
		launch launch
		want   string
		states []string
	}{
		"guidance in the final text keeps both answers":   {inText, ordinary(write), joined(strings.TrimSuffix(words(inText), "\n\nMANGO"), "\n\nMANGO"), []string{"acknowledged"}},
		"two messages before one answer make one section": {twoInText, ordinary(write), joined(strings.TrimSuffix(words(twoInText), "\n\nMANGO\nPAPAYA"), "\n\nMANGO\nPAPAYA"), []string{"acknowledged", "acknowledged"}},
		"guidance during a command leaves one answer":     {recorded(t, "guidance/during_command"), ordinary(write), "MANGO", []string{"acknowledged"}},
		"refused guidance never ends the turn":            {recorded(t, "guidance/refused"), ordinary(write), words(recorded(t, "guidance/refused")), []string{"rejected"}},
		"guidance is refused while a question waits":      {recorded(t, "question/by_value"), ordinary(write), "COLOR Green", []string{"rejected"}},
		"a question with its own text in read-only mode":  {recorded(t, "question/own_text"), ordinary(readOnly), words(recorded(t, "question/own_text")), nil},
		"two questions in one form":                       {recorded(t, "question/several"), ordinary(write), words(recorded(t, "question/several")), nil},
		"a resumed conversation":                          {recorded(t, "resumed"), resumed(write), words(recorded(t, "resumed")), nil},
	} {
		t.Run(name, func(t *testing.T) {
			c := test.launch.play(t, test.steps)
			if c.fault != nil || c.complete != nil || c.refused != nil || c.done != len(test.steps)-1 {
				t.Fatalf("fault %v, complete %v, refused %v, done at %d of %d", c.fault, c.complete, c.refused, c.done, len(test.steps))
			}
			for index, state := range test.states {
				if got := c.delivery([]string{firstSteer, secondSteer}[index]); got != state {
					t.Errorf("message %d is %q, want %q", index, got, state)
				}
			}
			test.launch.interpret(t, c).requireAnswer(t, test.want)
		})
	}
}

func TestRecordedFailures(t *testing.T) {
	for name, test := range map[string]struct{ file, permission, refusal, code string }{
		"a failure notice":                     {"failure/notice", write, "provider-failed: failure_notice", "provider_failed"},
		"a failure notice after some work":     {"failure/after_progress", write, "provider-failed: failure_notice", "provider_failed"},
		"no sign-in":                           {"signed_out", write, "authentication-unavailable", "authentication_unavailable"},
		"no answer after a refused permission": {"permission_request", readOnly, "empty-output", "empty_output"},
	} {
		t.Run(name, func(t *testing.T) {
			kind := ordinary(test.permission)
			kind.interpret(t, kind.play(t, recorded(t, test.file))).requireRefusal(t, test.refusal, test.code)
		})
	}
}

func TestSetupOrder(t *testing.T) {
	kind := ordinary(readOnly)
	kind.config.Model, kind.config.Effort = "gemini-4-neon", "low"
	c := kind.play(t, agy(initialized, opened, configured(3, "plan", "gemini-4-carbon", "medium"), configured(4, "plan", "gemini-4-neon", "high"), configured(5, "plan", "gemini-4-neon", "low"), chunk("step-1", "hi"), answered(briefID)))
	for index, want := range []string{
		`"method":"initialize"`, `"method":"session/new","params":{"cwd":"/work","mcpServers":[]}`,
		`"configId":"mode","value":"plan"`, `"configId":"model","value":"gemini-4-neon"`, `"configId":"thought_level","value":"low"`,
		`"id":"delegate-brief","method":"session/prompt"`,
	} {
		if index >= len(c.sent) || !strings.Contains(c.sent[index], want) {
			t.Fatalf("frame %d = %v, want %s", index, c.sent, want)
		}
	}
	if len(c.sent) != 6 || len(c.recorded) != 1 || c.recorded[0] != session || c.before != 2 {
		t.Fatalf("sent %v, recorded %v after %d frames", c.sent, c.recorded, c.before)
	}
	// agy runs a slash command only at the start of a prompt.
	if !strings.Contains(c.sent[5], `"text":"Delegated task brief.`) || !strings.Contains(c.sent[5], `\n\nthe brief"}]`) {
		t.Fatalf("brief = %s", c.sent[5])
	}
	kind.interpret(t, c).requireAnswer(t, "hi")
}

func TestOptionThatAgyDidNotTake(t *testing.T) {
	with := func(model, effort string) launch {
		kind := ordinary(write)
		kind.config.Model, kind.config.Effort = model, effort
		return kind
	}
	mode := configured(3, "accept-edits", "gemini-4-neon", "high")
	for name, test := range map[string]struct {
		launch launch
		lines  []string
		say    string
	}{
		"mode":           {ordinary(write), []string{configured(3, "default", "gemini-4-neon", "high")}, "did not take the mode."},
		"unknown model":  {with("nope", ""), []string{mode, refused("4", -32602)}, "did not take the model."},
		"unknown effort": {with("", "max"), []string{mode, refused("4", -32602)}, "did not take the effort."},
		"other effort":   {with("", "low"), []string{mode, configured(4, "accept-edits", "gemini-4-neon", "high")}, "did not take the effort."},
		"effort changes the model": {
			with("gemini-4-neon", "low"),
			[]string{mode, configured(4, "accept-edits", "gemini-4-neon", "high"), configured(5, "accept-edits", "gemini-4-carbon", "low")},
			"did not take the model.",
		},
		"model changes the mode": {with("gemini-4-neon", ""), []string{mode, configured(4, "default", "gemini-4-neon", "high")}, "did not take the mode."},
		"model ID names another effort": {
			with("gemini-4-neon-low", "high"), []string{mode, configured(4, "accept-edits", "gemini-4-neon", "low")}, "The model ID names one effort and --effort names another. Leave out --effort or make them match.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := test.launch.play(t, agy(append([]string{initialized, opened}, test.lines...)...))
			if c.fault == nil || c.sentWith("session/prompt") {
				t.Fatalf("fault %v, sent %v", c.fault, c.sent)
			}
			result := test.launch.interpret(t, c)
			result.requireRefusal(t, "provider-failed: option_refused", "provider_failed")
			if message := result.Diagnostics[0].Message; strings.TrimPrefix(message, "Antigravity ") != test.say {
				t.Fatalf("message = %q", message)
			}
		})
	}
}

func TestModelNamedWithItsOwnEffort(t *testing.T) {
	kind := ordinary(write)
	kind.config.Model, kind.config.Effort = "gemini-4-neon-low", "low"
	c := kind.play(t, agy(initialized, opened, configured(3, "accept-edits", "gemini-4-neon", "high"), configured(4, "accept-edits", "gemini-4-neon", "low"), configured(5, "accept-edits", "gemini-4-neon", "low"), chunk("step-1", "hi"), answered(briefID)))
	kind.interpret(t, c).requireAnswer(t, "hi")
}

func TestConversationThatDoesNotOpen(t *testing.T) {
	other := strings.Replace(opened, session, "00000000-0000-4000-8000-000000000000", 1)
	noResume := `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{}}}}`
	for name, test := range map[string]struct {
		launch        launch
		lines         []string
		refusal, code string
	}{
		"unknown to agy":     {resumed(write), []string{initialized, refused("2", -32603)}, "provider-failed: conversation_refused", "provider_failed"},
		"another one":        {resumed(write), []string{initialized, other}, "identity-mismatch", "identity_mismatch"},
		"no valid ID":        {ordinary(write), []string{initialized, strings.Replace(opened, session, "nope", 1)}, "identity-mismatch", "identity_mismatch"},
		"no resume":          {resumed(write), []string{noResume}, "provider-failed: seal_error", "provider_failed"},
		"another version":    {ordinary(write), []string{strings.Replace(initialized, `"protocolVersion":1`, `"protocolVersion":2`, 1)}, "provider-failed: seal_error", "provider_failed"},
		"refused initialize": {ordinary(write), []string{refused("1", -32603)}, "provider-failed: start_refused", "provider_failed"},
	} {
		t.Run(name, func(t *testing.T) {
			c := test.launch.play(t, agy(test.lines...))
			if c.fault == nil || len(c.recorded) != 0 || c.sentWith("session/prompt") {
				t.Fatalf("fault %v, recorded %v, sent %v", c.fault, c.recorded, c.sent)
			}
			test.launch.interpret(t, c).requireRefusal(t, test.refusal, test.code)
		})
	}
}

func TestProtocolRefusesAnotherPriorSession(t *testing.T) {
	kind := resumed(write)
	kind.expected.ID = "00000000-0000-4000-8000-000000000000"
	c := conversation{}
	live := kind.protocol(t, &c)
	if live == nil {
		t.Fatal("no protocol")
	}
	if _, err := newReducer(kind.config, ordinary(write).expected); err != nil {
		t.Fatal(err)
	}
	kind.expected.ID = "nope"
	if _, err := newReducer(kind.config, kind.expected); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("invalid conversation ID = %v", err)
	}
}

func TestGuidanceThatRacesTheEnd(t *testing.T) {
	kind := ordinary(write)
	// agy finished the brief before it read the message, so the message starts
	// a turn of its own in the same conversation.
	c := kind.play(t, append(append(begun(chunk("step-1", "ONE")), step{Steer: firstSteer}), agy(answered(briefID), chunk("step-2", "TWO"), answered("delegate-steer-"+firstSteer))...))
	if c.done != 7 || c.delivery(firstSteer) != "acknowledged" {
		t.Fatalf("done at %d, message %q", c.done, c.delivery(firstSteer))
	}
	kind.interpret(t, c).requireAnswer(t, "[delegate responses v1]\n[delegate response result_index=0 origin=caller bytes=3]\nONE\n[delegate response result_index=1 origin=guidance bytes=3]\nTWO\n")
}

func TestGuidanceAfterTheEndIsRefused(t *testing.T) {
	c := ordinary(write).play(t, append(begun(chunk("step-1", "ONE"), answered(briefID)), step{Steer: firstSteer}))
	if len(c.refused) != 1 || !errors.Is(c.refused[0], taskinteraction.ErrInteractionClosed) {
		t.Fatalf("refused = %v", c.refused)
	}
}

// The run cannot know what such an answer belongs to, and the sealed output does
// not show which prompts were sent, so the live run has to refuse it.
func TestAnswerAfterTheEndRejects(t *testing.T) {
	for name, extra := range map[string]string{
		"to guidance that was never sent":   answered("delegate-steer-" + secondSteer),
		"an error to guidance never sent":   refused(`"delegate-steer-`+secondSteer+`"`, -32603),
		"to the brief once more":            answered(briefID),
		"to a setup request once more":      configured(3, "accept-edits", "gemini-4-neon", "high"),
		"to a request with an ID of others": `{"jsonrpc":"2.0","id":"other","result":{}}`,
	} {
		t.Run(name, func(t *testing.T) {
			kind := ordinary(write)
			c := kind.play(t, begun(chunk("step-1", "ONE"), answered(briefID), chunk("step-2", "NOT ASKED"), extra))
			if c.done != 4 || c.fault == nil {
				t.Fatalf("done at %d, fault %v", c.done, c.fault)
			}
			if got := kind.interpret(t, c); got.Verdict != task.VerdictRejected {
				t.Fatalf("result = %+v, answer %q", got.Interpretation, got.answer)
			}
		})
	}
}

// Nothing waits any more, so the task fails, but the message is known to be refused.
func TestLastGuidanceRefused(t *testing.T) {
	kind := ordinary(write)
	c := kind.play(t, slices.Concat(begun(chunk("step-1", "ONE")), []step{{Steer: firstSteer}}, agy(answered(briefID), refused(`"delegate-steer-`+firstSteer+`"`, -32603))))
	if c.done != 6 || c.fault != nil || c.complete == nil || c.delivery(firstSteer) != "rejected" {
		t.Fatalf("done at %d, fault %v, complete %v, message %q", c.done, c.fault, c.complete, c.delivery(firstSteer))
	}
	kind.interpret(t, c).requireRefusal(t, "provider-failed: native_error", "provider_failed")
}

func TestTurnThatDoesNotComplete(t *testing.T) {
	steered := append(begun(chunk("step-1", "ONE")), step{Steer: firstSteer})
	steer := "delegate-steer-" + firstSteer
	for name, test := range map[string]struct {
		steps         []step
		refusal, code string
	}{
		"no answer to the brief":        {begun(chunk("step-1", "ONE")), "provider-failed: seal_error", "provider_failed"},
		"no answer to guidance":         {slices.Concat(steered, agy(answered(briefID), chunk("step-1", "more"))), "provider-failed: seal_error", "provider_failed"},
		"an error to the brief":         {begun(refused(`"delegate-brief"`, -32603)), "provider-failed: native_error", "provider_failed"},
		"another stop reason":           {begun(chunk("step-1", "ONE"), strings.Replace(answered(briefID), "end_turn", "max_tokens", 1)), "provider-failed: stop_reason=max_tokens", "provider_failed"},
		"a failure while guidance runs": {slices.Concat(steered, agy(answered(briefID), chunk("step-3", "\n⚠ boom\n"), answered(steer))), "provider-failed: failure_notice", "provider_failed"},
		"a second answer to the brief":  {slices.Concat(steered, agy(answered(briefID), answered(briefID))), "provider-failed: seal_error", "provider_failed"},
		"text of another conversation":  {begun(strings.Replace(chunk("step-1", "ONE"), session, "00000000-0000-4000-8000-000000000000", 1)), "identity-mismatch", "identity_mismatch"},
		"a line that is not JSON":       {begun(`nope`), "provider-failed: seal_error", "provider_failed"},
	} {
		t.Run(name, func(t *testing.T) {
			kind := ordinary(write)
			c := kind.play(t, test.steps)
			if c.done >= 0 || (c.fault == nil && c.complete == nil) {
				t.Fatalf("done at %d, fault %v, complete %v", c.done, c.fault, c.complete)
			}
			kind.interpret(t, c).requireRefusal(t, test.refusal, test.code)
		})
	}
}

func TestPermissionIsNeverGranted(t *testing.T) {
	ask := func(options string) string {
		return `{"jsonrpc":"2.0","id":"7","method":"session/request_permission","params":{"sessionId":"` + session + `","options":` + options + `}}`
	}
	allow := `{"optionId":"allow","kind":"allow_once"}`
	for _, permission := range []string{readOnly, write} {
		for options, want := range map[string]string{
			`[` + allow + `,{"optionId":"deny","kind":"reject_once"}]`: `{"jsonrpc":"2.0","id":"7","result":{"outcome":{"outcome":"selected","optionId":"deny"}}}`,
			`[` + allow + `]`: `{"jsonrpc":"2.0","id":"7","result":{"outcome":{"outcome":"cancelled"}}}`,
		} {
			c := ordinary(permission).play(t, begunIn(permission, ask(options)))
			if c.fault != nil || c.sent[len(c.sent)-1] != want {
				t.Errorf("%s: fault %v, sent %v", permission, c.fault, c.sent)
			}
		}
	}
}

func TestQuestionReplies(t *testing.T) {
	c := ordinary(write).play(t, recorded(t, "question/by_value"))
	if !c.sentWith(`{"jsonrpc":"2.0","id":"1","result":{"action":"accept","content":{"q1":"2"}}}`) {
		t.Fatalf("the reply does not carry the value of the option: %v", c.sent)
	}
	var shown *taskinteraction.InteractionRequest
	resolved := false
	for _, event := range c.events {
		if event.Kind == "request" {
			shown = event.Request
		}
		resolved = resolved || (event.Kind == "resolved" && shown != nil && event.RequestID == shown.ID)
	}
	if shown == nil || !resolved || len(shown.Questions) != 1 || !shown.Questions[0].FreeText || len(shown.Questions[0].Choices) != 2 {
		t.Fatalf("question = %+v, resolved %t", shown, resolved)
	}
	if c = ordinary(readOnly).play(t, recorded(t, "question/own_text")); !c.sentWith(`"result":{"action":"accept","content":{"q1_other":"Purple"}}`) {
		t.Fatalf("the reply does not carry the typed text: %v", c.sent)
	}
}

func TestRequestThatCannotBeShown(t *testing.T) {
	ask := func(method, params string) string {
		return `{"jsonrpc":"2.0","id":9,"method":"` + method + `","params":{"sessionId":"` + session + `"` + params + `}}`
	}
	for name, test := range map[string]struct {
		line, want string
		declined   bool
	}{
		"form with a number": {ask("elicitation/create", `,"mode":"form","message":"m","requestedSchema":{"type":"object","properties":{"q":{"type":"number"}}}`), `{"jsonrpc":"2.0","id":9,"result":{"action":"decline"}}`, true},
		"link":               {ask("elicitation/create", `,"mode":"url","message":"m","url":"https://example.com"`), `"error":{"code":-32602`, true},
		"file read":          {ask("fs/read_text_file", `,"path":"/etc/hosts"`), `"error":{"code":-32601`, false},
	} {
		t.Run(name, func(t *testing.T) {
			kind := ordinary(write)
			c := kind.play(t, append(begun(test.line), agy(chunk("step-1", "hi"), answered(briefID))...))
			if c.fault != nil || !strings.Contains(c.sent[len(c.sent)-1], test.want) {
				t.Fatalf("fault %v, sent %v", c.fault, c.sent)
			}
			got := kind.interpret(t, c)
			got.requireAnswer(t, "hi")
			if declined := len(got.Diagnostics) == 1 && got.Diagnostics[0].Code == "question_declined" && got.Diagnostics[0].Event == 4; declined != test.declined {
				t.Fatalf("diagnostics = %+v", got.Diagnostics)
			}
		})
	}
}
