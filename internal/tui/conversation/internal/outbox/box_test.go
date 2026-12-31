package outbox

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/taskread"
)

func letter(id string) Letter {
	return Letter{Task: "task", Message: taskinteraction.InteractionMessage{ID: id, Kind: "steer", Text: "use tabs"}}
}

func (b *Box) holds(id string) bool {
	held, _, _, found := b.Held("task")
	return found && held.Message.ID == id
}

func refusal(id string, code taskread.Code) record.Submission {
	return record.Submission{MessageID: id, Error: &record.Error{Code: string(code), Message: "why"}}
}

func TestAnUnclearSaveIsOnlyRepeatedAsItWas(t *testing.T) {
	box := New()
	if !box.Post(letter("1")) || box.Post(letter("2")) {
		t.Fatal("a second message went out beside the first")
	}
	if _, repeated := box.Repeat("task"); repeated {
		t.Fatal("a save that still runs was repeated")
	}
	for _, code := range []taskread.Code{taskread.ObservationFailed, taskread.EvidenceInvalid, taskread.ObservationTimeout, taskread.Cancelled, taskread.ControlBusy, "later code"} {
		if result := box.Answer("task", refusal("1", code)); result != Open {
			t.Fatalf("%s settled the message: %d", code, result)
		}
		if box.Post(letter("2")) {
			t.Fatalf("%s let another message out", code)
		}
		if same, repeated := box.Repeat("task"); !repeated || same.Message.ID != "1" || same.Message.Text != "use tabs" {
			t.Fatalf("repeated %+v", same)
		}
	}
	if box.Answer("task", record.Submission{MessageID: "1"}) != Open || !box.holds("1") {
		t.Fatal("no answer at all settled the message")
	}
	if box.Answer("task", record.Submission{MessageID: "1", Delivery: &taskinteraction.InteractionDelivery{State: "unknown"}}) != Saved || box.holds("1") {
		t.Fatal("a saved message is still open")
	}
}

func TestARefusedMessageMayBeReplaced(t *testing.T) {
	for _, code := range []taskread.Code{taskread.InvalidRequest, taskread.InteractionUnavailable, taskread.InteractionConflict, taskread.InteractionClosed, taskread.InteractionRequestInvalid, taskread.TaskPruned} {
		box := New()
		box.Post(letter("1"))
		if box.Answer("task", refusal("1", code)) != Refused || !box.Post(letter("2")) {
			t.Errorf("%s keeps the message open", code)
		}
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
	if box.Answer("task", refusal("1", taskread.InteractionClosed)) != Ignored || !box.holds("2") {
		t.Fatal("a late answer settled another message")
	}
}
