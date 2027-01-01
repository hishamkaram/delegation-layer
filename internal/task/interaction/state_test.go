package interaction

import (
	"errors"
	"strings"
	"syscall"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/choice"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/dismissal"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/selection"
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
		err := validateInteractionAnswers(map[string][]string{"choice": {test.answer}}, []InteractionQuestion{question}, InteractionCapabilities{Version: CurrentVersion})
		if test.accepted != (err == nil) || errors.Is(err, choice.ErrLabel) != test.label || !test.accepted && !errors.Is(err, ErrInteractionRequest) {
			t.Errorf("answer %q, free text %t: %v", test.answer, test.freeText, err)
		}
	}
}

// openRequest asks one request of a runner that declared the version.
func openRequest(version int, request InteractionRequest) (InteractionState, error) {
	state := InteractionState{}
	request.ID, request.TurnID = "request", "turn-1"
	err := ApplyInteractionEvent(&state, InteractionEvent{Sequence: 1, Kind: "ready", TurnID: "turn-1", Capabilities: &InteractionCapabilities{Version: version, Clarification: true, Steering: true}})
	if err == nil {
		err = ApplyInteractionEvent(&state, InteractionEvent{Sequence: 2, Kind: "request", Request: &request})
	}
	return state, err
}

func TestJournalVersionsThisReleaseReads(t *testing.T) {
	for version, accepted := range map[int]bool{0: true, 1: false, 2: true, 3: true, 4: true, 5: false} {
		if _, err := openRequest(version, InteractionRequest{Questions: []InteractionQuestion{{ID: "q", Text: "Which?", FreeText: true}}}); accepted != (err == nil) {
			t.Errorf("version %d: %v", version, err)
		}
	}
}

func TestAnEventSaysHowMuchOutputItFollowedOnlyToARunnerThatReadsIt(t *testing.T) {
	for name, test := range map[string]struct {
		version  int
		bytes    int64
		accepted bool
	}{
		"nothing written yet": {version: 4, accepted: true},
		"some output":         {version: 4, bytes: 7, accepted: true},
		"below zero":          {version: 4, bytes: -1},
		"an earlier runner":   {version: 3, bytes: 7},
		"the first release":   {version: 0, bytes: 7},
	} {
		ready := InteractionEvent{Sequence: 1, Kind: "ready", TurnID: "turn-1", Capabilities: &InteractionCapabilities{Version: test.version}, StdoutBytes: &test.bytes}
		if err := ApplyInteractionEvent(&InteractionState{}, ready); test.accepted != (err == nil) || !test.accepted && !errors.Is(err, ErrInteractionRequest) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAnOpenQuestionKnowsWhichEventAskedIt(t *testing.T) {
	request := InteractionRequest{Questions: []InteractionQuestion{{ID: "q", Text: "Which?", FreeText: true}}}
	state, err := openRequest(CurrentVersion, request)
	if err != nil || state.PendingRequests[0].Sequence != 2 {
		t.Fatalf("%+v, %v", state.PendingRequests, err)
	}
	request.ID, request.TurnID = "request", "turn-1"
	for _, event := range []InteractionEvent{{Sequence: 3, Kind: "resolved", RequestID: "request", TurnID: "turn-1"}, {Sequence: 4, Kind: "request", Request: &request}} {
		if err = ApplyInteractionEvent(&state, event); err != nil {
			t.Fatal(err)
		}
	}
	if len(state.PendingRequests) != 1 || state.PendingRequests[0].Sequence != 4 || request.Sequence != 0 {
		t.Fatalf("asked again: %+v", state.PendingRequests)
	}
}

// An earlier runner rejects a whole record for one field it does not know.
func TestNewQuestionFieldsNeedARunnerThatReadsThem(t *testing.T) {
	question := InteractionQuestion{ID: "q", Text: "Which?", Options: []string{"a", "b"}, Multiple: true}
	optional, limited := question, question
	optional.Optional = true
	limited.MaxChoices = 1
	for name, request := range map[string]InteractionRequest{
		"optional":    {Questions: []InteractionQuestion{optional}},
		"limited":     {Questions: []InteractionQuestion{limited}},
		"dismissible": {Questions: []InteractionQuestion{question}, Dismissible: true},
	} {
		if _, err := openRequest(2, request); !errors.Is(err, ErrInteractionRequest) {
			t.Errorf("%s for the previous release: %v", name, err)
		}
		if _, err := openRequest(3, request); err != nil {
			t.Errorf("%s for this release: %v", name, err)
		}
	}
	limited.MinChoices = 2
	if _, err := openRequest(3, InteractionRequest{Questions: []InteractionQuestion{limited}}); !errors.Is(err, selection.ErrInvalid) || !errors.Is(err, ErrInteractionRequest) {
		t.Errorf("limits nobody can meet: %v", err)
	}
}

func TestAnswersMustFitEveryQuestion(t *testing.T) {
	state, err := openRequest(CurrentVersion, InteractionRequest{Questions: []InteractionQuestion{
		{ID: "one", Text: "One?", Options: []string{"a", "b"}},
		{ID: "some", Text: "Some?", Options: []string{"a", "b", "c"}, Multiple: true, Optional: true, MinChoices: 1, MaxChoices: 2},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name     string
		answers  map[string][]string
		accepted bool
	}{
		{name: "both", answers: map[string][]string{"one": {"a"}, "some": {"a", "b"}}, accepted: true},
		{name: "optional left out", answers: map[string][]string{"one": {"a"}}, accepted: true},
		{name: "required left out", answers: map[string][]string{"some": {"a"}}},
		{name: "unknown question", answers: map[string][]string{"one": {"a"}, "other": {"a"}}},
		{name: "too many", answers: map[string][]string{"one": {"a"}, "some": {"a", "b", "c"}}},
		{name: "two for a single choice", answers: map[string][]string{"one": {"a", "b"}}},
		{name: "repeated", answers: map[string][]string{"one": {"a"}, "some": {"a", "a"}}},
		{name: "empty list", answers: map[string][]string{"one": {"a"}, "some": {}}},
		{name: "not offered", answers: map[string][]string{"one": {"z"}}},
	} {
		message := InteractionMessage{ID: strings.Repeat("a", 32), Kind: "reply", TurnID: "turn-1", RequestID: "request", Answers: test.answers}
		err := ValidateInteractionMessage(message, state)
		if test.accepted != (err == nil) || !test.accepted && (!errors.Is(err, ErrInteractionRequest) || !errors.Is(err, selection.ErrMismatch)) {
			t.Errorf("%s: %v", test.name, err)
		}
	}
}

// The previous release saved such answers, and its journals must stay readable.
func TestRepeatedAnswersInAnEarlierJournalAreRead(t *testing.T) {
	question := InteractionQuestion{ID: "q", Text: "Which?", Options: []string{"a", "b"}, Multiple: true}
	message := InteractionMessage{ID: strings.Repeat("a", 32), Kind: "reply", TurnID: "turn-1", RequestID: "request", Answers: map[string][]string{"q": {"a", "a"}}}
	for _, version := range []int{0, 2} {
		state, err := openRequest(version, InteractionRequest{Questions: []InteractionQuestion{question}})
		if err != nil {
			t.Fatal(err)
		}
		if err = ApplyInteractionEvent(&state, InteractionEvent{Sequence: 3, Kind: "message", Message: &message}); err != nil {
			t.Errorf("version %d: %v", version, err)
		}
	}
}

func TestOnlyADismissibleRequestEndsWithoutAnAnswer(t *testing.T) {
	question := InteractionQuestion{ID: "q", Text: "Which?", FreeText: true, Optional: true}
	for _, test := range []struct {
		name        string
		dismissible bool
		action      string
		answers     map[string][]string
		want        error
	}{
		{name: "decline", dismissible: true, action: dismissal.Decline},
		{name: "cancel", dismissible: true, action: dismissal.Cancel},
		{name: "skip every optional question", dismissible: true},
		{name: "provider only takes answers", action: dismissal.Decline, want: dismissal.ErrNotDismissible},
		{name: "with answers", dismissible: true, action: dismissal.Decline, answers: map[string][]string{"q": {"x"}}, want: dismissal.ErrInvalid},
		{name: "unknown action", dismissible: true, action: "ignore", want: dismissal.ErrInvalid},
	} {
		state, err := openRequest(CurrentVersion, InteractionRequest{Questions: []InteractionQuestion{question}, Dismissible: test.dismissible})
		if err != nil {
			t.Fatal(err)
		}
		message := InteractionMessage{ID: strings.Repeat("a", 32), Kind: "reply", TurnID: "turn-1", RequestID: "request", Action: test.action, Answers: test.answers}
		if err = ValidateInteractionMessage(message, state); !errors.Is(err, test.want) || test.want != nil && !errors.Is(err, ErrInteractionRequest) {
			t.Errorf("%s: %v", test.name, err)
		}
	}
	state, err := openRequest(CurrentVersion, InteractionRequest{Questions: []InteractionQuestion{question}, Dismissible: true})
	if err != nil {
		t.Fatal(err)
	}
	state.Capabilities.Steering = true
	steer := InteractionMessage{ID: strings.Repeat("a", 32), Kind: "steer", TurnID: "turn-1", Text: "Go on", Action: dismissal.Decline}
	if err = ValidateInteractionMessage(steer, state); !errors.Is(err, ErrInteractionRequest) {
		t.Errorf("guidance carried a dismissal: %v", err)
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

// An event is refused for what it holds only when nothing else went wrong.
func TestEventRefusedIsTheWholeError(t *testing.T) {
	question := func(q InteractionQuestion) error {
		state := InteractionState{}
		if err := ApplyInteractionEvent(&state, InteractionEvent{Sequence: 1, Kind: "ready", TurnID: "turn-1", Capabilities: &InteractionCapabilities{Clarification: true, Steering: true, Version: 3}}); err != nil {
			t.Fatal(err)
		}
		return ApplyInteractionEvent(&state, InteractionEvent{Sequence: 2, Kind: "request", Request: &InteractionRequest{ID: "r", TurnID: "turn-1", Blocking: true, Questions: []InteractionQuestion{q}}})
	}
	for name, refused := range map[string]error{
		"malformed choices":   question(InteractionQuestion{ID: "q", Text: "Choose", Choices: []choice.Choice{{Value: "", Label: ""}}}),
		"malformed selection": question(InteractionQuestion{ID: "q", Text: "Choose", Options: []string{"a", "b"}, Multiple: true, MinChoices: 2, MaxChoices: 1}),
		"too large":           &EventTooLargeError{Kind: "request"},
		"conflict":            ErrInteractionConflict,
		"ended":               ErrInteractionClosed,
	} {
		t.Run(name, func(t *testing.T) {
			if refused == nil || !EventRefused(refused) {
				t.Fatalf("not taken as a refusal of the event: %v", refused)
			}
			for _, fault := range []error{syscall.EIO, task.ErrEvidenceFault, errors.New("close the journal")} {
				if EventRefused(errors.Join(refused, fault)) {
					t.Errorf("%v is hidden by the refusal", fault)
				}
			}
		})
	}
	if EventRefused(nil) || EventRefused(syscall.EIO) {
		t.Error("an error without a refusal reads as one")
	}
}
