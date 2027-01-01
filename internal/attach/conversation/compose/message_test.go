package compose_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/attach/conversation/compose"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/dismissal"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/selection"
)

type (
	question = taskinteraction.InteractionQuestion
	answer   = compose.Answer
)

// state is a task that takes everything and waits for this request.
func state(request taskinteraction.InteractionRequest) taskinteraction.InteractionState {
	return taskinteraction.InteractionState{
		TurnID:          "turn",
		Capabilities:    taskinteraction.InteractionCapabilities{Version: taskinteraction.CurrentVersion, Clarification: true, Steering: true},
		PendingRequests: []taskinteraction.InteractionRequest{request},
	}
}

func valid(message taskinteraction.InteractionMessage, request taskinteraction.InteractionRequest) error {
	message.ID, message.TurnID = strings.Repeat("1", 32), "turn"
	return taskinteraction.ValidateInteractionMessage(message, state(request))
}

func TestEveryKindOfQuestionIsAnsweredWithWhatWasMeant(t *testing.T) {
	plain := question{ID: "q", Text: "?", Options: []string{"Blue", "Red"}}
	valued := question{ID: "q", Text: "?", Choices: []choice.Choice{{Label: "Blue", Value: "b"}, {Label: "Red", Value: "r"}, {Label: "Green", Value: "g"}}}
	several, open := valued, valued
	several.Multiple, several.MinChoices, several.MaxChoices = true, 2, 2
	open.FreeText = true
	openSeveral := open
	openSeveral.Multiple = true
	// The first label is the value of the second choice.
	crossed := question{ID: "q", Text: "?", FreeText: true, Choices: []choice.Choice{{Label: "fast", Value: "1"}, {Label: "slow", Value: "fast"}}}
	twins := question{ID: "q", Text: "?", FreeText: true, Choices: []choice.Choice{{Label: "same", Value: "1"}, {Label: "same", Value: "2"}}}
	optional := question{ID: "q", Text: "?", FreeText: true, Optional: true}
	for name, test := range map[string]struct {
		question question
		fill     func(answer) answer
		want     []string
		refused  error
	}{
		"an option":                      {question: plain, fill: func(a answer) answer { return a.Pick(plain, 1) }, want: []string{"Red"}},
		"a choice sends its value":       {question: valued, fill: func(a answer) answer { return a.Pick(valued, 0) }, want: []string{"b"}},
		"the last single choice counts":  {question: valued, fill: func(a answer) answer { return a.Pick(valued, 0).Pick(valued, 2) }, want: []string{"g"}},
		"no such choice changes nothing": {question: valued, fill: func(a answer) answer { return a.Pick(valued, 1).Pick(valued, 3).Pick(valued, -1) }, want: []string{"r"}},
		"several in the offered order":   {question: several, fill: func(a answer) answer { return a.Pick(several, 2).Pick(several, 0) }, want: []string{"b", "g"}},
		"taken back": {question: several, fill: func(a answer) answer {
			return a.Pick(several, 0).Pick(several, 1).Pick(several, 0).Pick(several, 2)
		}, want: []string{"r", "g"}},
		"too few":                      {question: several, fill: func(a answer) answer { return a.Pick(several, 0) }, refused: selection.ErrMismatch},
		"too many":                     {question: several, fill: func(a answer) answer { return a.Pick(several, 0).Pick(several, 1).Pick(several, 2) }, refused: selection.ErrMismatch},
		"typed":                        {question: open, fill: func(a answer) answer { return a.Type(open, " a\nb \n") }, want: []string{"a\nb"}},
		"typing replaces the choice":   {question: open, fill: func(a answer) answer { return a.Pick(open, 0).Type(open, "teal") }, want: []string{"teal"}},
		"a choice replaces the typing": {question: open, fill: func(a answer) answer { return a.Type(open, "teal").Pick(open, 0) }, want: []string{"b"}},
		"typing beside several":        {question: openSeveral, fill: func(a answer) answer { return a.Pick(openSeveral, 1).Type(openSeveral, "teal") }, want: []string{"r", "teal"}},
		"a typed label is that choice": {question: open, fill: func(a answer) answer { return a.Type(open, "Red") }, want: []string{"r"}},
		"typed and picked is one":      {question: openSeveral, fill: func(a answer) answer { return a.Pick(openSeveral, 1).Type(openSeveral, "Red") }, want: []string{"r"}},
		"the label a person saw wins":  {question: crossed, fill: func(a answer) answer { return a.Type(crossed, "fast") }, want: []string{"1"}},
		"a label of two choices":       {question: twins, fill: func(a answer) answer { return a.Type(twins, "same") }, refused: choice.ErrLabel},
		"nothing":                      {question: open, fill: func(a answer) answer { return a.Type(open, " \n") }, refused: selection.ErrMismatch},
		"typed where only choices are": {question: valued, fill: func(a answer) answer { return a.Type(valued, "teal") }, refused: selection.ErrMismatch},
		"optional and skipped":         {question: optional, fill: func(a answer) answer { return a }},
	} {
		t.Run(name, func(t *testing.T) {
			request := taskinteraction.InteractionRequest{ID: "ask", TurnID: "turn", Questions: []question{test.question}}
			filled := test.fill(answer{})
			message := compose.Reply(request, []answer{filled})
			checked, saved := compose.Check(test.question, filled), valid(message, request)
			if test.refused != nil {
				if !errors.Is(checked, test.refused) || saved == nil {
					t.Fatalf("checked %v, saved %v", checked, saved)
				}
				return
			}
			if checked != nil || saved != nil || !reflect.DeepEqual(message.Answers["q"], test.want) {
				t.Fatalf("answers %q, checked %v, saved %v", message.Answers, checked, saved)
			}
		})
	}
}

func TestSeveralQuestionsAreAnsweredAtOnce(t *testing.T) {
	request := taskinteraction.InteractionRequest{ID: "ask", TurnID: "turn", Dismissible: true, Questions: []question{
		{ID: "color", Text: "?", Options: []string{"Blue", "Red"}},
		{ID: "why", Text: "?", FreeText: true, Optional: true},
		{ID: "name", Text: "?", FreeText: true},
	}}
	message := compose.Reply(request, []answer{answer{}.Pick(request.Questions[0], 0), {}, answer{}.Type(request.Questions[2], "Ada")})
	if want := map[string][]string{"color": {"Blue"}, "name": {"Ada"}}; !reflect.DeepEqual(message.Answers, want) || valid(message, request) != nil {
		t.Fatalf("message %+v, %v", message, valid(message, request))
	}
	for _, action := range []string{dismissal.Decline, dismissal.Cancel} {
		if dismissed := compose.Dismiss(request, action); dismissed.Action != action || valid(dismissed, request) != nil {
			t.Fatalf("dismissed %+v: %v", dismissed, valid(dismissed, request))
		}
	}
	if guide := compose.Guide("faster"); valid(guide, request) != nil {
		t.Fatalf("guide %+v", guide)
	}
}
