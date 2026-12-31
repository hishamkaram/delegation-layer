package pending_test

import (
	"encoding/json"
	"errors"
	"strconv"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/provider/acp/elicitation/pending"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
)

func echo(native json.RawMessage, form string) ([]byte, error) {
	return []byte(string(native) + form), nil
}

func open(t *testing.T, requests *pending.Requests[string]) string {
	t.Helper()
	id, ended, err := requests.Open(json.RawMessage("0"), "form")
	if err != nil || ended != nil {
		t.Fatal(err)
	}
	return id
}

func ends(events []taskinteraction.InteractionEvent, id string) bool {
	return len(events) == 1 && events[0].Kind == "resolved" && events[0].RequestID == id
}

func TestAWrittenAnswerEndsItsRequestOnce(t *testing.T) {
	var requests pending.Requests[string]
	id := open(t, &requests)
	failure := errors.New("cannot encode")
	if _, err := requests.Answer(id, "first", func(json.RawMessage, string) ([]byte, error) { return nil, failure }); !errors.Is(err, failure) {
		t.Fatalf("encoding failure = %v", err)
	}
	if frame, err := requests.Answer(id, "second", echo); err != nil || string(frame) != "0form" {
		t.Fatalf("answer after a failed encoding = %q, %v", frame, err)
	}
	if _, err := requests.Answer(id, "third", echo); !errors.Is(err, taskinteraction.ErrInteractionRequest) {
		t.Fatalf("second response = %v", err)
	}
	if events := requests.Written("guidance"); events != nil {
		t.Fatalf("another message ended the request: %+v", events)
	}
	if events := requests.Written("second"); !ends(events, id) {
		t.Fatalf("written answer = %+v", events)
	}
	if events, respond := requests.Withdraw(json.RawMessage("0")); events != nil || respond {
		t.Fatalf("withdrawal after the answer = %+v, respond %t", events, respond)
	}
}

func TestAWithdrawnRequestGetsOneResponseAndOneEnd(t *testing.T) {
	t.Run("before an answer", func(t *testing.T) {
		var requests pending.Requests[string]
		id := open(t, &requests)
		if events, respond := requests.Withdraw(json.RawMessage("0")); !ends(events, id) || !respond {
			t.Fatalf("withdrawal = %+v, respond %t", events, respond)
		}
		if _, err := requests.Answer(id, "late", echo); !errors.Is(err, taskinteraction.ErrInteractionRequest) {
			t.Fatalf("late answer = %v", err)
		}
	})
	t.Run("while an answer is written", func(t *testing.T) {
		var requests pending.Requests[string]
		id := open(t, &requests)
		if _, err := requests.Answer(id, "answer", echo); err != nil {
			t.Fatal(err)
		}
		if events, respond := requests.Withdraw(json.RawMessage("0")); !ends(events, id) || respond {
			t.Fatalf("withdrawal = %+v, respond %t", events, respond)
		}
		if events, respond := requests.Withdraw(json.RawMessage("0")); events != nil || respond {
			t.Fatalf("repeated withdrawal = %+v, respond %t", events, respond)
		}
		if events := requests.Written("answer"); events != nil {
			t.Fatalf("the request ended twice: %+v", events)
		}
	})
	t.Run("unknown", func(t *testing.T) {
		var requests pending.Requests[string]
		if events, respond := requests.Withdraw(json.RawMessage("9")); events != nil || respond {
			t.Fatalf("withdrawal = %+v, respond %t", events, respond)
		}
	})
}

func TestOpenRequestsAreBoundedAndDistinct(t *testing.T) {
	var requests pending.Requests[string]
	open(t, &requests)
	if _, _, err := requests.Open(json.RawMessage("0"), "form"); !errors.Is(err, taskinteraction.ErrInteractionConflict) {
		t.Fatalf("reused native ID = %v", err)
	}
	for index := 1; index < pending.Limit; index++ {
		if _, _, err := requests.Open(json.RawMessage(strconv.Itoa(index)), "form"); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := requests.Open(json.RawMessage("999"), "form"); !errors.Is(err, taskinteraction.ErrInteractionConflict) {
		t.Fatalf("no bound: %v", err)
	}
	// The bound counts waiting questions, not all questions of the turn.
	if _, respond := requests.Withdraw(json.RawMessage("1")); !respond {
		t.Fatal("the withdrawn question did not wait")
	}
	if _, _, err := requests.Open(json.RawMessage("999"), "form"); err != nil {
		t.Fatal(err)
	}
}

// A provider can read an answer and use its request ID again before the writer
// reports that answer.
func TestAnAnsweredRequestIDCanBeUsedAgain(t *testing.T) {
	var requests pending.Requests[string]
	id := open(t, &requests)
	if _, err := requests.Answer(id, "first", echo); err != nil {
		t.Fatal(err)
	}
	again, ended, err := requests.Open(json.RawMessage("0"), "new")
	if err != nil || again != id || !ends(ended, id) {
		t.Fatalf("asked again: %q %+v %v", again, ended, err)
	}
	requireOnlyTheNewQuestion(t, &requests, id)
}

func TestAWithdrawnRequestIDCanBeUsedAgain(t *testing.T) {
	var requests pending.Requests[string]
	id := open(t, &requests)
	if _, err := requests.Answer(id, "first", echo); err != nil {
		t.Fatal(err)
	}
	requests.Withdraw(json.RawMessage("0"))
	if _, ended, err := requests.Open(json.RawMessage("0"), "new"); err != nil || ended != nil {
		t.Fatalf("the withdrawn question ended again: %+v %v", ended, err)
	}
	requireOnlyTheNewQuestion(t, &requests, id)
}

func requireOnlyTheNewQuestion(t *testing.T, requests *pending.Requests[string], id string) {
	t.Helper()
	if events := requests.Written("first"); events != nil {
		t.Fatalf("the earlier answer ended the new question: %+v", events)
	}
	if frame, err := requests.Answer(id, "second", echo); err != nil || string(frame) != "0new" {
		t.Fatalf("answer to the new question = %q, %v", frame, err)
	}
	if events := requests.Written("second"); !ends(events, id) {
		t.Fatalf("written answer = %+v", events)
	}
}

func TestOneIDHasManySpellings(t *testing.T) {
	var requests pending.Requests[string]
	id, _, err := requests.Open(json.RawMessage(`"q/1"`), "form")
	if err != nil {
		t.Fatal(err)
	}
	if number := open(t, &requests); number == id {
		t.Fatal("a number and a string share an ID")
	}
	if events, respond := requests.Withdraw(json.RawMessage(`"\u0071\/1"`)); !ends(events, id) || !respond {
		t.Fatalf("withdrawal = %+v, respond %t", events, respond)
	}
	if events, respond := requests.Withdraw(json.RawMessage(`"0"`)); events != nil || respond {
		t.Fatalf("the string 0 withdrew the number 0: %+v, respond %t", events, respond)
	}
	if events, respond := requests.Withdraw(json.RawMessage("-0")); len(events) != 1 || !respond {
		t.Fatalf("withdrawal of the number 0 = %+v, respond %t", events, respond)
	}
}
