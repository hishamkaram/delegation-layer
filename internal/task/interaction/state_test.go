package interaction

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
)

func interactionFixture(t *testing.T) InteractionState {
	t.Helper()
	state := InteractionState{}
	events := []InteractionEvent{
		{Sequence: 1, Kind: "ready", TurnID: "turn-1", Capabilities: &InteractionCapabilities{Clarification: true, Steering: true}},
		{Sequence: 2, Kind: "request", Request: &InteractionRequest{ID: "request-1", TurnID: "turn-1", Blocking: true, Questions: []InteractionQuestion{{ID: "choice", Text: "Choose a destination", Options: []string{"staging", "production"}}}}},
	}
	for _, event := range events {
		if err := ApplyInteractionEvent(&state, event); err != nil {
			t.Fatal(err)
		}
	}
	return state
}

func TestInteractionAnswersAreBoundToOutstandingQuestions(t *testing.T) {
	state := interactionFixture(t)
	message := InteractionMessage{ID: strings.Repeat("a", 32), Kind: "reply", TurnID: "turn-1", RequestID: "request-1", Answers: map[string][]string{"choice": {"staging"}}}
	if err := ValidateInteractionMessage(message, state); err != nil {
		t.Fatal(err)
	}
	for _, answers := range []map[string][]string{nil, {"wrong": {"staging"}}, {"choice": {"staging", "production"}}, {"choice": {"arbitrary"}}, {"choice": {""}}} {
		message.Answers = answers
		if err := ValidateInteractionMessage(message, state); !errors.Is(err, ErrInteractionRequest) {
			t.Fatalf("answers %v: %v", answers, err)
		}
	}
}

func TestInteractionDeliveryCannotReplayOrRegress(t *testing.T) {
	state := interactionFixture(t)
	message := InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", TurnID: "turn-1", Text: "Focus on latency"}
	if err := ApplyInteractionEvent(&state, InteractionEvent{Sequence: 3, Kind: "message", Message: &message}); err != nil {
		t.Fatal(err)
	}
	for i, status := range []string{"unknown", "sent", "acknowledged"} {
		if err := ApplyInteractionEvent(&state, InteractionEvent{Sequence: uint64(i + 4), Kind: "delivery", Delivery: &InteractionDelivery{MessageID: message.ID, State: status}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, status := range []string{"queued", "unknown", "sent", "rejected"} {
		if err := ApplyInteractionEvent(&state, InteractionEvent{Sequence: 7, Kind: "delivery", Delivery: &InteractionDelivery{MessageID: message.ID, State: status}}); !errors.Is(err, ErrInteractionConflict) {
			t.Fatalf("regression %s: %v", status, err)
		}
	}
}

func TestInteractionCloseRejectsQueuedButPreservesUncertainDelivery(t *testing.T) {
	state := interactionFixture(t)
	for i, id := range []string{strings.Repeat("a", 32), strings.Repeat("b", 32)} {
		message := InteractionMessage{ID: id, Kind: "steer", TurnID: "turn-1", Text: "Focus"}
		if err := ApplyInteractionEvent(&state, InteractionEvent{Sequence: uint64(i + 3), Kind: "message", Message: &message}); err != nil {
			t.Fatal(err)
		}
	}
	if err := ApplyInteractionEvent(&state, InteractionEvent{Sequence: 5, Kind: "delivery", Delivery: &InteractionDelivery{MessageID: state.Deliveries[0].MessageID, State: "unknown"}}); err != nil {
		t.Fatal(err)
	}
	if err := ApplyInteractionEvent(&state, InteractionEvent{Sequence: 6, Kind: "closed"}); err != nil {
		t.Fatal(err)
	}
	if !state.Closed || len(state.PendingRequests) != 0 || state.Deliveries[0].State != "unknown" || state.Deliveries[1].State != "rejected" {
		t.Fatalf("bad closure: %+v", state)
	}
	if state.PendingRequests == nil {
		t.Fatal("closed interaction encoded pending_requests as null")
	}
	if err := ApplyInteractionEvent(&state, InteractionEvent{Sequence: 7, Kind: "ready"}); !errors.Is(err, ErrInteractionClosed) {
		t.Fatalf("reopened closed interaction: %v", err)
	}
}

func TestEndedInteractionNamesWhatNobodyAnswered(t *testing.T) {
	for _, test := range []struct {
		name       string
		version    int
		unanswered int
	}{
		{name: "this release", version: CurrentVersion, unanswered: 1},
		{name: "previous release", version: 0, unanswered: 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			open := interactionFixture(t)
			open.Capabilities.Version = test.version
			open.Deliveries = []InteractionDelivery{{MessageID: "sent", State: "sent"}, {MessageID: "queued", State: "queued"}}
			ended := Ended(open)
			if !ended.Closed || ended.PendingRequests == nil || len(ended.PendingRequests) != 0 || len(ended.UnansweredRequests) != test.unanswered {
				t.Fatalf("ended state: %+v", ended)
			}
			if test.unanswered == 1 && ended.UnansweredRequests[0].ID != "request-1" {
				t.Fatalf("unanswered: %+v", ended.UnansweredRequests)
			}
			if ended.Deliveries[0].State != "sent" || ended.Deliveries[1].State != "rejected" {
				t.Fatalf("deliveries: %+v", ended.Deliveries)
			}
			if open.Closed || len(open.PendingRequests) != 1 || open.Deliveries[1].State != "queued" {
				t.Fatalf("ending changed the open state: %+v", open)
			}
		})
	}
}

func TestQuestionOffersOptionsOrChoicesNeverBoth(t *testing.T) {
	choices := []choice.Choice{{Label: "Staging", Value: "env-1"}}
	for _, test := range []struct {
		name     string
		version  int
		question InteractionQuestion
		accepted bool
	}{
		{name: "choices", version: CurrentVersion, question: InteractionQuestion{Choices: choices}, accepted: true},
		{name: "choices for a runner that rejects them", question: InteractionQuestion{Choices: choices}},
		{name: "both", version: CurrentVersion, question: InteractionQuestion{Choices: choices, Options: []string{"Staging"}}},
		{name: "invalid choice", version: CurrentVersion, question: InteractionQuestion{Choices: []choice.Choice{{Label: "Staging"}}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			state := InteractionState{TurnID: "turn-1", Capabilities: InteractionCapabilities{Version: test.version, Clarification: true}}
			test.question.ID, test.question.Text = "choice", "Where?"
			err := ApplyInteractionEvent(&state, InteractionEvent{Sequence: 1, Kind: "request", Request: &InteractionRequest{ID: "request", TurnID: "turn-1", Questions: []InteractionQuestion{test.question}}})
			if test.accepted != (err == nil) || !test.accepted && !errors.Is(err, ErrInteractionRequest) {
				t.Fatalf("question: %v", err)
			}
		})
	}
}

func TestChoiceIsAnsweredByItsValue(t *testing.T) {
	question := InteractionQuestion{ID: "choice", Choices: []choice.Choice{{Label: "Staging", Value: "env-1"}, {Label: "Production", Value: "env-2"}}}
	for _, test := range []struct {
		answer             string
		freeText, accepted bool
		label              bool
	}{
		{answer: "env-2", accepted: true},
		{answer: "Production", label: true},
		{answer: "Production", freeText: true, label: true},
		{answer: "elsewhere"},
		{answer: "elsewhere", freeText: true, accepted: true},
	} {
		question.FreeText = test.freeText
		err := validateInteractionAnswers(map[string][]string{"choice": {test.answer}}, []InteractionQuestion{question})
		if test.accepted != (err == nil) || errors.Is(err, choice.ErrLabel) != test.label || !test.accepted && !errors.Is(err, ErrInteractionRequest) {
			t.Errorf("answer %q, free text %t: %v", test.answer, test.freeText, err)
		}
	}
}

func TestAMessageLearnsWhichAbilityTheTaskLacks(t *testing.T) {
	question := InteractionRequest{ID: "request", TurnID: "turn", Questions: []InteractionQuestion{{ID: "q", Text: "?", FreeText: true}}}
	steer := InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", TurnID: "turn", Text: "Focus"}
	reply := InteractionMessage{ID: strings.Repeat("a", 32), Kind: "reply", TurnID: "turn", RequestID: "request", Answers: map[string][]string{"q": {"yes"}}}
	state := InteractionState{TurnID: "turn", PendingRequests: []InteractionRequest{question}}
	able := state
	able.Capabilities = InteractionCapabilities{Clarification: true, Steering: true}
	for name, test := range map[string]struct {
		message InteractionMessage
		reason  UnavailableReason
	}{"steer": {steer, SteeringUnsupported}, "reply": {reply, ClarificationUnsupported}} {
		var unavailable *UnavailableError
		if err := ValidateInteractionMessage(test.message, state); !errors.As(err, &unavailable) || unavailable.Reason != test.reason {
			t.Errorf("%s without the ability: %v", name, err)
		}
		if err := ValidateInteractionMessage(test.message, able); err != nil {
			t.Errorf("%s with the ability: %v", name, err)
		}
	}
	reply.Text = "also this"
	if err := ValidateInteractionMessage(reply, able); !errors.Is(err, ErrInteractionRequest) {
		t.Errorf("an answer with extra text: %v", err)
	}
}
