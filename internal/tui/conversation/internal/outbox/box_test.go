package outbox

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/unsent"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

func letter(id string) Letter {
	return Letter{Task: "task", Letter: unsent.Letter{Message: taskinteraction.InteractionMessage{ID: id, Kind: "steer", Text: "use tabs"}}}
}

func (b *Box) holds(id string) bool {
	held, _, _, found := b.Held("task")
	return found && held.Message.ID == id
}

func refusal(id string, code taskread.Code) record.Submission {
	return record.Submission{MessageID: id, Error: &record.Error{Code: string(code), Message: "why"}}
}

func TestAnUnclearMessageIsOnlyRepeatedAsItWas(t *testing.T) {
	box := New()
	if !box.Post(letter("1")) || box.Post(letter("2")) {
		t.Fatal("a second message went out beside the first")
	}
	if _, repeated := box.Repeat("task"); repeated {
		t.Fatal("a save that still runs was repeated")
	}
	for range 2 {
		if !box.Settle("task", "1", Open, "why") || box.Post(letter("2")) {
			t.Fatal("an unclear save let another message out")
		}
		if same, repeated := box.Repeat("task"); !repeated || same.Message.ID != "1" || same.Message.Text != "use tabs" {
			t.Fatalf("repeated %+v", same)
		}
	}
	if !box.Settle("task", "1", Saved, "") || box.holds("1") {
		t.Fatal("a saved message is still open")
	}
}

func TestOnlyAFactAboutTheRecordsSettlesASave(t *testing.T) {
	for _, code := range []taskread.Code{taskread.ObservationFailed, taskread.EvidenceInvalid, taskread.ObservationTimeout, taskread.Cancelled, taskread.ControlBusy, "later code"} {
		if result, problem := Judge(refusal("1", code)); result != Open || problem != "why" {
			t.Errorf("%s: %d, %q", code, result, problem)
		}
	}
	for _, code := range []taskread.Code{taskread.InvalidRequest, taskread.InteractionUnavailable, taskread.InteractionConflict, taskread.InteractionClosed, taskread.InteractionRequestInvalid, taskread.TaskPruned} {
		if result, problem := Judge(refusal("1", code)); result != Refused || problem != "why" {
			t.Errorf("%s: %d, %q", code, result, problem)
		}
	}
	if result, problem := Judge(record.Submission{MessageID: "1"}); result != Open || problem == "" {
		t.Errorf("no answer at all: %d, %q", result, problem)
	}
	if result, _ := Judge(record.Submission{Delivery: &taskinteraction.InteractionDelivery{State: "unknown"}}); result != Saved {
		t.Errorf("a saved message: %d", result)
	}
	if Unsaved(false) != Refused || Unsaved(true) != Open {
		t.Error("a save that never began says something about an earlier one")
	}
}

func TestARefusedMessageMayBeReplaced(t *testing.T) {
	box := New()
	box.Post(letter("1"))
	if !box.Settle("task", "1", Refused, "why") || !box.Post(letter("2")) {
		t.Fatal("a refused message is still open")
	}
}

func TestTheRecordsOfTheTaskSettleAMessage(t *testing.T) {
	box := New()
	box.Post(letter("1"))
	if _, settled := box.Seen("task", "2"); settled {
		t.Fatal("the wrong message settled it")
	}
	if own, settled := box.Seen("task", "1"); !settled || own.Message.ID != "1" {
		t.Fatalf("settled %+v", own)
	}
	box.Post(letter("2"))
	if box.Settle("task", "1", Refused, "why") || !box.holds("2") {
		t.Fatal("a late answer settled another message")
	}
}

func TestAMessageOfAnEarlierScreenStandsInTheWay(t *testing.T) {
	box := New()
	box.Restore(letter("2"))
	if box.Post(letter("3")) || box.Unsettled("task").Message.ID != "2" {
		t.Fatal("a message went out beside one from an earlier screen")
	}
	if _, repeated := box.Repeat("task"); !repeated {
		t.Fatal("it cannot be sent again")
	}
}
