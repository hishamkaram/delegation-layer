package elicitation_test

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/acp/elicitation"
	"github.com/hishamkaram/delegation-layer/internal/providerjson"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
)

func parse(params string) (elicitation.Form, error) {
	return elicitation.Parse(providerjson.Value{Reader: strings.NewReader(params), End: int64(len(params))})
}

func formOf(properties, required string) string {
	return `{"mode":"form","sessionId":"ses_1","toolCallId":"call_1","message":"Questions","requestedSchema":{"type":"object","properties":` + properties + `,"required":` + required + `}}`
}

func TestFormBecomesQuestions(t *testing.T) {
	for _, test := range []struct {
		name, properties, required string
		want                       []taskinteraction.InteractionQuestion
	}{
		{
			// Recorded from OpenCode 2.6.6, where labels are the values.
			name:       "one choice and typed text",
			properties: `{"q0":{"type":"string","title":"Color","description":"Choose a color","oneOf":[{"const":"Blue","title":"Blue","description":"Calm"},{"const":"Green","title":"Green","description":"Green"}]},"q0_custom":{"type":"string","title":"Color (other)","description":"Type your own answer"}}`,
			required:   `[]`,
			want: []taskinteraction.InteractionQuestion{
				{ID: "q0", Text: "Questions\nColor: Choose a color\nBlue: Calm", Options: []string{"Blue", "Green"}, Optional: true},
				{ID: "q0_custom", Text: "Color (other): Type your own answer", FreeText: true, Optional: true},
			},
		},
		{
			name:       "several choices with values and limits",
			properties: `{"fruit":{"type":"array","title":"Fruit","minItems":1,"maxItems":5,"items":{"anyOf":[{"const":"a","title":"Apple"},{"const":"p","title":"Pear"}]},"default":["p"]}}`,
			required:   `["fruit"]`,
			want: []taskinteraction.InteractionQuestion{{
				ID: "fruit", Text: "Questions\nFruit\nChoose at least 1.\nChoose at most 5.\nSuggested answer: Pear", Multiple: true, MinChoices: 1, MaxChoices: 5,
				Choices: []choice.Choice{{Label: "Apple", Value: "a"}, {Label: "Pear", Value: "p"}},
			}},
		},
		{
			name:       "plain values keep the provider's order",
			properties: `{"z":{"type":"string","enum":["2","1"],"default":"1"},"a":{"type":"array","items":{"type":"string","enum":["x"]}}}`,
			required:   `["a"]`,
			want: []taskinteraction.InteractionQuestion{
				{ID: "z", Text: "Questions\nSuggested answer: 1", Options: []string{"2", "1"}, Optional: true},
				{ID: "a", Text: "a", Options: []string{"x"}, Multiple: true, Optional: true},
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			form, err := parse(formOf(test.properties, test.required))
			if err != nil {
				t.Fatal(err)
			}
			questions := form.Questions()
			if !reflect.DeepEqual(questions, test.want) {
				t.Fatalf("questions\n got %+v\nwant %+v", questions, test.want)
			}
			// The journal must accept every question this package produces.
			state := taskinteraction.InteractionState{}
			for index, event := range []taskinteraction.InteractionEvent{
				{Kind: "ready", TurnID: "turn", Capabilities: &taskinteraction.InteractionCapabilities{Version: taskinteraction.CurrentVersion, Clarification: true}},
				{Kind: "request", Request: &taskinteraction.InteractionRequest{ID: "request", TurnID: "turn", Questions: questions, Dismissible: true}},
			} {
				event.Sequence = uint64(index + 1)
				if err = taskinteraction.ApplyInteractionEvent(&state, event); err != nil {
					t.Fatalf("journal refused the question: %v", err)
				}
			}
		})
	}
}

func describedBy(text string) string {
	return formOf(`{"q":{"type":"string","description":"`+text+`"}}`, `[]`)
}

// Only the saved size counts, so ordinary long text is still shown.
func TestLongQuestionIsShown(t *testing.T) {
	for _, text := range []string{strings.Repeat("x", 128*1024), strings.Repeat("<b>long</b> ", 5*1024)} {
		if form, err := parse(describedBy(text)); err != nil || !strings.Contains(form.Questions()[0].Text, strings.TrimSpace(text)) {
			t.Errorf("%d bytes: %v", len(text), err)
		}
	}
}

func TestUnknownFormIsNeverGuessed(t *testing.T) {
	field := func(body string) string { return formOf(`{"q":`+body+`}`, `[]`) }
	for name, params := range map[string]string{
		"number":              field(`{"type":"number"}`),
		"yes or no":           field(`{"type":"boolean"}`),
		"format":              field(`{"type":"string","format":"email"}`),
		"pattern":             field(`{"type":"string","pattern":"a+"}`),
		"length":              field(`{"type":"string","maxLength":3}`),
		"unknown keyword":     field(`{"type":"string","step":2}`),
		"option without text": field(`{"type":"string","enum":[1]}`),
		"no options":          field(`{"type":"string","enum":[]}`),
		"repeated value":      field(`{"type":"string","enum":["a","a"]}`),
		"two option lists":    field(`{"type":"string","enum":["a"],"oneOf":[{"const":"a"}]}`),
		"list of anything":    field(`{"type":"array","items":{"type":"string"}}`),
		"list of numbers":     field(`{"type":"array","items":{"type":"number","enum":["1"]}}`),
		"too many required":   field(`{"type":"array","minItems":2,"items":{"enum":["a"]}}`),
		"no answer allowed":   field(`{"type":"array","maxItems":0,"items":{"enum":["a"]}}`),
		"foreign default":     field(`{"type":"string","enum":["a"],"default":"b"}`),
		"blank name":          formOf(`{" ":{"type":"string"}}`, `[]`),
		"repeated name":       formOf(`{"q":{"type":"string"},"q":{"type":"string"}}`, `[]`),
		"unknown required":    formOf(`{"q":{"type":"string"}}`, `["other"]`),
		"no fields":           formOf(`{}`, `[]`),
		"no schema":           `{"mode":"form","message":"Hello"}`,
		"no message":          `{"mode":"form","requestedSchema":{"type":"object","properties":{"q":{"type":"string"}}}}`,
		"not an object":       `[]`,
		"too large":           describedBy(strings.Repeat("x", 192*1024)),
		"too large as saved":  describedBy(strings.Repeat("<", 44*1024)),
	} {
		if form, err := parse(params); !errors.Is(err, elicitation.ErrUnsupported) || errors.Is(err, elicitation.ErrMode) {
			t.Errorf("%s: form %+v, error %v", name, form, err)
		}
	}
	for name, params := range map[string]string{
		"address":     `{"mode":"url","message":"Open","url":"https://example.com","elicitationId":"1"}`,
		"not a name":  `{"mode":7}`,
		"longer name": `{"mode":"form-v2"}`,
	} {
		if _, err := parse(params); !errors.Is(err, elicitation.ErrMode) {
			t.Errorf("%s: error %v", name, err)
		}
	}
}

func TestReplyCarriesTheOfferedValues(t *testing.T) {
	form, err := parse(formOf(`{"mode":{"type":"string","oneOf":[{"const":"opt-7","title":"Fast"}]},"fruit":{"type":"array","items":{"enum":["Apple","Pear"]}},"note":{"type":"string"}}`, `[]`))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, action string
		answers      map[string][]string
		want         string
	}{
		{"answers", "", map[string][]string{"mode": {"opt-7"}, "fruit": {"Pear"}, "note": {"a <b>"}}, `{"action":"accept","content":{"fruit":["Pear"],"mode":"opt-7","note":"a \u003cb\u003e"}}`},
		{"every question skipped", "", nil, `{"action":"accept","content":{}}`},
		{"decline", "decline", nil, `{"action":"decline"}`},
		{"cancel", "cancel", nil, `{"action":"cancel"}`},
	} {
		reply, replyErr := form.Reply(test.action, test.answers)
		encoded, encodeErr := json.Marshal(reply)
		if replyErr != nil || encodeErr != nil || string(encoded) != test.want {
			t.Errorf("%s: %s, %v, %v; want %s", test.name, encoded, replyErr, encodeErr, test.want)
		}
	}
	// ACP requires this field, but its list names no minimum.
	required, err := parse(formOf(`{"fruit":{"type":"array","items":{"enum":["Apple"]}},"least":{"type":"array","minItems":1,"items":{"enum":["Fig"]}}}`, `["fruit","least"]`))
	if err != nil {
		t.Fatal(err)
	}
	if questions := required.Questions(); !questions[0].Optional || questions[1].Optional {
		t.Errorf("questions that need no choice: %+v", questions)
	}
	reply, err := required.Reply("", map[string][]string{"least": {"Fig"}})
	if encoded, encodeErr := json.Marshal(reply); err != nil || encodeErr != nil || string(encoded) != `{"action":"accept","content":{"fruit":[],"least":["Fig"]}}` {
		t.Errorf("nothing chosen: %s, %v, %v", encoded, err, encodeErr)
	}
	if _, err = form.Reply("approve", nil); err == nil {
		t.Error("an unknown action was sent")
	}
	if capability, encodeErr := json.Marshal(elicitation.Capability{}); encodeErr != nil || string(capability) != `{"form":{}}` {
		t.Errorf("capability = %s, %v", capability, encodeErr)
	}
}
