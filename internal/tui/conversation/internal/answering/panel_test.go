package answering

import (
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/attach/conversation/compose"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

func request() taskinteraction.InteractionRequest {
	return taskinteraction.InteractionRequest{ID: "r", Dismissible: true, Questions: []taskinteraction.InteractionQuestion{
		{ID: "color", Text: "Color?", Options: []string{"blue", "red"}},
		{ID: "parts", Text: "Parts?", Options: []string{"a", "b", "c"}, Multiple: true, MinChoices: 2, MaxChoices: 2},
		{ID: "note", Text: "Note?", FreeText: true, Optional: true},
	}}
}

func accept(t *testing.T, panel *Panel, answers []compose.Answer) *taskinteraction.InteractionMessage {
	t.Helper()
	message, err := panel.Accept(answers)
	if err != nil {
		t.Fatal(err)
	}
	return message
}

func TestOneReplyAnswersEveryQuestion(t *testing.T) {
	panel, answers := New(request()), make([]compose.Answer, 3)
	panel.Step(1)
	if accept(t, panel, answers) != nil {
		t.Fatal("the first answer was sent alone")
	}
	answers[1] = panel.Toggle(answers[1])
	if _, err := panel.Accept(answers); err == nil || err.Error() != "pick exactly 2 with Space, then press Enter" {
		t.Fatalf("one of two parts: %v", err)
	}
	panel.Select(2)
	answers[1] = panel.Toggle(answers[1])
	if accept(t, panel, answers) != nil {
		t.Fatal("two answers were sent alone")
	}
	message := accept(t, panel, answers)
	if want := map[string][]string{"color": {"red"}, "parts": {"a", "c"}}; message == nil || message.RequestID != "r" || !reflect.DeepEqual(message.Answers, want) {
		t.Fatalf("%+v", message)
	}
}

func TestGoingBackKeepsTheAnswersAndAGapStopsTheReply(t *testing.T) {
	panel, answers := New(request()), make([]compose.Answer, 3)
	accept(t, panel, answers)
	panel.Back()
	if _, at := panel.Question(); at != 0 || answers[0].Empty() {
		t.Fatalf("question %d, answers %+v", at, answers)
	}
	answers[0] = compose.Answer{}
	panel.show(2)
	if message, err := panel.Accept(answers); message != nil || err == nil {
		t.Fatalf("a reply without an answer: %+v", message)
	}
	if _, at := panel.Question(); at != 0 {
		t.Fatalf("the open question is 0, shown %d", at)
	}
}

func TestSkippingDropsWhatWasTyped(t *testing.T) {
	panel, answers := New(request()), []compose.Answer{{Picked: []int{0}}, {Picked: []int{0, 1}}, {Text: "typed"}}
	panel.show(2)
	panel.Select(1)
	message := accept(t, panel, answers)
	if _, answered := message.Answers["note"]; answered {
		t.Fatalf("%+v", message)
	}
}

func TestEndingAQuestionNeedsTwoEnters(t *testing.T) {
	for row, action := range map[int]string{2: "decline", 3: "cancel"} {
		panel, answers := New(request()), make([]compose.Answer, 3)
		panel.Select(row)
		if accept(t, panel, answers) != nil || !panel.Confirming() {
			t.Fatal("the first Enter ended the question")
		}
		panel.Step(0)
		if panel.Confirming() || accept(t, panel, answers) != nil {
			t.Fatal("the confirmation outlived a move")
		}
		if message := accept(t, panel, answers); message == nil || message.Action != action || message.Answers != nil {
			t.Fatalf("%s: %+v", action, message)
		}
	}
	firm := request()
	firm.Dismissible = false
	if rows := New(firm).Rows(); len(rows) != 2 {
		t.Fatalf("%+v", rows)
	}
}

func TestAClosedQuestionTakesNothing(t *testing.T) {
	panel := New(request())
	panel.Close()
	if message, err := panel.Accept(make([]compose.Answer, 3)); message != nil || err == nil {
		t.Fatalf("%+v", message)
	}
}
