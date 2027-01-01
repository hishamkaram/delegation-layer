package conversation

import (
	"errors"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/testutil/unsentfolder"
)

func TestEachWindowKeepsItsOwnText(t *testing.T) {
	shared := &unsentfolder.Folder{}
	one, watch := window(t, shared)
	one.send(watch, working())
	one.press("enter", "use tabs")
	other, watch := window(t, shared)
	other.send(watch, working())
	other.press("enter", "be quick")
	one.leave()
	other.leave()

	next, watch := window(t, shared)
	next.shows("Text that you did not send before is still here", "There is more")
	next.send(watch, working())
	next.press("tab")
	next.shows("> use tabs")
	next.press("enter")
	await(t, next.saves)
	next.answer(delivery("accepted"))
	// The rest comes once the task is opened again.
	next.pane.Open(second)
	next.watching()
	next.pane.Open(first)
	next.send(next.watching(), working())
	next.shows("Text that you did not send before is still here")
	next.press("tab")
	next.shows("> be quick")
	next.leave()
	if kept := shared.Only(first); !kept.Equal(drafted("be quick")) {
		t.Fatalf("%+v", kept)
	}
}

// What is unclear comes first, and a file that cannot be read is named beside it.
func TestAWindowTellsWhatElseWasLeft(t *testing.T) {
	shared := &unsentfolder.Folder{}
	one, watch := window(t, shared)
	one.send(watch, working())
	one.press("enter", "be quick")
	other, watch := window(t, shared)
	other.send(watch, working())
	other.press("enter", "use tabs", "enter")
	await(t, other.saves)
	other.answer(fault("observation_failed"))
	other.leave()
	one.leave()
	shared.Damage(first, errors.New("unsent-3.json: damaged file; it stays in /home/person/"+strings.Repeat("folder/", 9)))

	next, watch := window(t, shared)
	next.send(watch, working())
	const unclear = "The last message may or may not be saved"
	next.shows(unclear, "There is more that you did not send", "unsent-3.json", "Enter send the same again")
	// Where there is no room for all of it, a part of each is there.
	next.pane.Resize(38, 11)
	next.shows("The last message may or may not", "Cannot read kept text: unsent-3.json", "Enter send the same again")
}

// Another window must neither see nor end what runs here.
func TestAWindowDoesNotTouchTheMessageOfAnother(t *testing.T) {
	shared := &unsentfolder.Folder{}
	one, watch := window(t, shared)
	one.send(watch, working())
	one.press("enter", "use tabs", "enter")
	await(t, one.saves)

	other, watch := window(t, shared)
	other.send(watch, working())
	other.press("tab")
	other.shows("What the task should know")
	other.press("be quick", "enter")
	if line := await(t, other.saves); line.Message.Text != "be quick" {
		t.Fatalf("%+v", line)
	}
	other.answer(fault("observation_failed"))
	other.leave()
	one.answer(delivery("accepted"))
	one.leave()
	if kept := shared.Only(first); kept.Letter == nil || kept.Letter.Message.Text != "be quick" {
		t.Fatalf("%+v", kept)
	}
}

// Each window got its own go-ahead. The task itself refuses a second one.
func TestAStartThatTheTaskRefusesKeepsItsText(t *testing.T) {
	shared := &unsentfolder.Folder{}
	starting := func() *fixture {
		f, watch := window(t, shared)
		f.send(watch, finishes(true))
		f.press("enter", "go on", "enter", "30m", "enter", "enter")
		return f
	}
	one, other := starting(), starting()
	one.start(func(a app.Arguments) app.OperationResult { return created(a.SuccessorTaskID) })
	other.start(func(app.Arguments) app.OperationResult {
		return app.OperationResult{Response: controlresponse.Envelope{TaskRecord: "not_created"}, Err: errors.New("the session is busy")}
	})
	other.shows("Not started: the session is busy")
	one.leave()
	other.leave()
	if kept := shared.Only(first); kept.Start != nil || len(kept.Drafts) != 2 {
		t.Fatalf("%+v", kept)
	}
}

func TestTheSmallestScreenNamesAFileThatCannotBeRead(t *testing.T) {
	shared := &unsentfolder.Folder{}
	shared.Leave(first, drafted("use tabs"))
	shared.Damage(first, errors.New("unsent-3.json: damaged file; it stays in /home/person/"+strings.Repeat("folder/", 9)))
	f, watch := window(t, shared)
	f.send(watch, working())
	f.pane.Resize(38, 11)
	f.shows("Cannot read kept text: unsent-3.json")
}
