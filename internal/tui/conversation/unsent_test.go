package conversation

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/app"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/unsent"
	"github.com/hishamkaram/delegation-layer/internal/testutil/unsentfolder"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/following"
)

func drafted(text string) unsent.Written {
	return unsent.Written{Drafts: []unsent.Draft{{Place: unsent.Place{Use: unsent.Guidance}, Text: text}}}
}

// leave closes the window, waits until it has kept everything and ends its process.
func (f *fixture) leave() {
	f.t.Helper()
	f.pane.Shutdown()
	f.tracker.Stop()
	ctx, cancel := context.WithTimeout(f.t.Context(), time.Minute)
	defer cancel()
	if !f.tracker.Join(ctx) {
		f.t.Fatal("the last save never ended")
	}
	f.process.End()
}

// settled gives the pane everything that is under way.
func (f *fixture) settled() {
	f.t.Helper()
	synctest.Wait()
	for len(f.messages) > 0 {
		f.pane.Update(<-f.messages)
		synctest.Wait()
	}
}

// second lets the pane keep what waits for its second.
func (f *fixture) second() {
	f.t.Helper()
	time.Sleep(keepEvery)
	f.settled()
}

func TestUnsentTextWaitsForTheNextWindow(t *testing.T) {
	shared := &unsentfolder.Folder{}
	f, watch := window(t, shared)
	f.send(watch, working())
	f.press("enter", "use tabs")
	f.leave()
	next, watch := window(t, shared)
	next.shows("Text that you did not send before is still here")
	next.send(watch, working())
	next.press("tab")
	next.shows("use tabs")
	next.press("enter")
	if line := await(t, next.saves); line.Message.Text != "use tabs" {
		t.Fatalf("%+v", line)
	}
	next.answer(delivery("accepted"))
	next.leave()
	if kept := shared.Only(first); !kept.Empty() {
		t.Fatalf("a sent text is still kept: %+v", kept)
	}
}

func TestTypingIsKeptOnceASecond(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, watch := opened(t)
		f.send(watch, working())
		f.press("enter")
		for range 30 {
			f.press("x")
			time.Sleep(keepEvery / 10)
			f.settled()
		}
		f.second()
		if text := guidanceIn(f.folder); text != strings.Repeat("x", 30) || f.folder.Saves() > 4 {
			t.Fatalf("%q is kept after %d saves", text, f.folder.Saves())
		}
		saves := f.folder.Saves()
		f.press("up", "esc", "up")
		f.second()
		if f.folder.Saves() != saves {
			t.Fatal("nothing changed, but it was kept again")
		}
	})
}

func guidanceIn(shared *unsentfolder.Folder) string {
	if draft := shared.Only(first).At(unsent.Place{Use: unsent.Guidance}); draft != nil {
		return draft.Text
	}
	return ""
}

// A crash can come right after the task took a message. The message has to be
// kept by then, so that the next window does not send it as a new one.
func TestAMessageIsKeptBeforeItIsSent(t *testing.T) {
	shared := &unsentfolder.Folder{}
	f, watch := window(t, shared)
	f.send(watch, working())
	f.press("enter", "use tabs", "enter")
	sent := await(t, f.saves)
	crashed := shared.Only(first)
	if crashed.Letter == nil || crashed.Letter.Message.ID != sent.Message.ID {
		t.Fatalf("sent before it was kept: %+v", crashed)
	}
	f.answer(delivery("accepted"))

	for name, settle := range map[string]func(*fixture, *watched){
		"the task has it": func(next *fixture, watch *watched) {
			next.send(watch, record.Record{Message: &record.Message{InteractionMessage: sent.Message}}, working())
		},
		"the task does not have it": func(next *fixture, watch *watched) {
			next.send(watch, working())
			next.press("enter")
			if again := await(next.t, next.saves); again.Message.ID != sent.Message.ID || again.Message.Text != "use tabs" {
				next.t.Fatalf("sent as another message: %+v", again)
			}
			next.answer(delivery("accepted"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			folder := &unsentfolder.Folder{}
			folder.Leave(first, crashed)
			next, watch := window(t, folder)
			next.shows("may or may not be saved")
			settle(next, watch)
			next.press("enter")
			next.shows("What the task should know")
			next.leave()
			if kept := folder.Only(first); !kept.Empty() || len(next.saves) != 0 {
				t.Fatalf("still kept: %+v", kept)
			}
		})
	}
}

func TestNothingIsSentThatCannotBeKept(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, working(), finishes(true))
	f.folder.Fail(errors.New("the disk is full"))
	f.press("enter", "go on", "enter", "30m", "enter", "enter")
	f.until(func(message tea.Msg) bool { _, is := message.(started); return is })
	f.shows("Not started: the disk is full")
	if len(f.starts) != 0 {
		t.Fatal("it started a task")
	}
	f.folder.Fail(nil)
	f.press("enter")
	a := f.start(func(a app.Arguments) app.OperationResult { return created(a.SuccessorTaskID) })
	if string(a.BriefBytes) != "go on" {
		t.Fatalf("%+v", a.Values)
	}
	f.watching()
}

// A start that a crash interrupted may have made its task.
func TestTheNextWindowDoesNotStartASecondTask(t *testing.T) {
	shared := &unsentfolder.Folder{}
	f, watch := window(t, shared)
	f.send(watch, finishes(true))
	f.press("enter", "go on", "enter", "30m", "enter", "enter")
	a := await(t, f.starts)
	crashed := shared.Only(first)
	f.results <- app.OperationResult{Response: controlresponse.Envelope{TaskRecord: "unknown"}, Err: errors.New("lost")}
	f.until(func(message tea.Msg) bool { _, is := message.(started); return is })
	if crashed.Start == nil || crashed.Start.TaskID != a.SuccessorTaskID {
		t.Fatalf("started before it was kept: %+v", crashed)
	}
	again := &unsentfolder.Folder{}
	again.Leave(first, crashed)
	next, watch := window(t, again)
	next.send(watch, finishes(true))
	next.shows("The new task may or may not exist")
	next.press("enter")
	repeated := next.start(func(a app.Arguments) app.OperationResult { return created(a.SuccessorTaskID) })
	if repeated.SuccessorTaskID != a.SuccessorTaskID || string(repeated.BriefBytes) != "go on" || repeated.Config.Budget != "30m" {
		t.Fatalf("%+v", repeated.Values)
	}
	next.watching()
	next.leave()
	if kept := again.Only(first); !kept.Empty() {
		t.Fatalf("still kept: %+v", kept)
	}
}

func TestAnAnswerToAQuestionThatIsOverIsShownUntilItIsDropped(t *testing.T) {
	for name, sent := range map[string][]record.Record{
		"the question is still known": {working(color(4)), asks(color(4)), working()},
		"the question is too old":     {working()},
	} {
		t.Run(name, func(t *testing.T) {
			shared := &unsentfolder.Folder{}
			shared.Leave(first, unsent.Written{Drafts: []unsent.Draft{{Place: unsent.Place{Use: unsent.Answer, Question: 4}, Text: "green"}}})
			f, watch := window(t, shared)
			f.send(watch, sent...)
			f.press("tab", "tab")
			f.shows("the question is closed", "Your own answer: green")
			f.press("esc")
			f.leave()
			if kept := shared.Only(first); !kept.Empty() || len(f.saves) != 0 {
				t.Fatalf("still kept: %+v", kept)
			}
		})
	}
}

func TestTextThatCannotBeReadIsReported(t *testing.T) {
	shared := &unsentfolder.Folder{}
	shared.Fail(errors.New("unsent text is damaged"))
	f, watch := window(t, shared)
	f.shows("Something that was not sent before cannot be read: unsent text is damaged")
	f.send(watch, working())
	f.press("enter", "use tabs", "enter")
	f.until(func(message tea.Msg) bool { _, is := message.(saved); return is })
	f.shows("Not sent: unsent text is damaged", "use tabs")
	if len(f.saves) != 0 {
		t.Fatal("it was sent")
	}
}

func sentElsewhere(text string) unsent.Written {
	message := taskinteraction.InteractionMessage{ID: second, Kind: "steer", Text: text}
	return unsent.Written{Letter: &unsent.Letter{Message: message, Drafts: drafted(text).Drafts}}
}

// A person can leave a task after its folder was read and before the pane heard
// of it.
func TestWhatNobodySawStaysKept(t *testing.T) {
	want := sentElsewhere("use tabs")
	want.Start = &unsent.Start{TaskID: strings.Repeat("c", 32), Brief: "go on", Budget: "30m"}
	want.Drafts = []unsent.Draft{{Place: unsent.Place{Use: unsent.Answer, Question: 4}, Text: "green"}}
	for name, leave := range map[string]func(*fixture){
		"the window closes": func(f *fixture) { f.leave() },
		"another task and back": func(f *fixture) {
			f.pane.Open(second)
			await(f.t, f.watches)
			f.pane.Open(first)
			await(f.t, f.watches)
			for range 3 {
				f.until(func(message tea.Msg) bool { _, is := message.(following.Opened); return is })
			}
			f.shows("The new task may or may not exist")
			f.leave()
		},
	} {
		t.Run(name, func(t *testing.T) {
			shared := &unsentfolder.Folder{}
			shared.Leave(first, want)
			f := entering(t, shared)
			await(t, f.watches)
			leave(f)
			if kept := shared.Only(first); !kept.Equal(want) {
				t.Fatalf("lost: %+v", kept)
			}
		})
	}
}

// The answer to an operation can come after the screen has closed.
func TestAnOperationThatEndsAfterTheScreenIsSettled(t *testing.T) {
	message := func(answer record.Submission) func(*fixture, *watched) {
		return func(f *fixture, watch *watched) {
			f.send(watch, working())
			f.press("enter", "use tabs", "enter")
			await(f.t, f.saves)
			f.pane.Shutdown()
			f.answers <- answer
		}
	}
	start := func(result app.OperationResult) func(*fixture, *watched) {
		return func(f *fixture, watch *watched) {
			f.send(watch, finishes(true))
			f.press("enter", "go on", "enter", "30m", "enter", "enter")
			await(f.t, f.starts)
			f.pane.Shutdown()
			f.results <- result
		}
	}
	wanted := unsent.Written{Drafts: []unsent.Draft{{Place: unsent.Place{Use: unsent.Brief}, Text: "go on"}, {Place: unsent.Place{Use: unsent.Budget}, Text: "30m"}}}
	for name, row := range map[string]struct {
		do      func(*fixture, *watched)
		want    unsent.Written
		unclear bool
	}{
		"saved":       {do: message(delivery("accepted"))},
		"refused":     {do: message(fault("interaction_closed")), want: drafted("use tabs")},
		"unclear":     {do: message(fault("observation_failed")), unclear: true},
		"created":     {do: start(created(second))},
		"not created": {do: start(app.OperationResult{Response: controlresponse.Envelope{TaskRecord: "not_created"}, Err: errors.New("busy")}), want: wanted},
		"lost":        {do: start(app.OperationResult{Response: controlresponse.Envelope{TaskRecord: "unknown"}, Err: errors.New("lost")}), unclear: true},
	} {
		t.Run(name, func(t *testing.T) {
			f, watch := opened(t)
			row.do(f, watch)
			f.leave()
			switch kept := f.folder.Only(first); {
			case row.unclear && (kept.Letter == nil) == (kept.Start == nil):
				t.Fatalf("the next window does not know: %+v", kept)
			case !row.unclear && !kept.Equal(row.want):
				t.Fatalf("%+v", kept)
			}
		})
	}
}

func TestARefusedStartLosesNoText(t *testing.T) {
	f, watch := opened(t)
	asked, answer := make(chan struct{}), make(chan error)
	f.pane.options.MayContinue = func(context.Context, string) error {
		close(asked)
		return <-answer
	}
	f.send(watch, finishes(true))
	f.press("enter", "go on", "enter", "30m", "enter", "enter")
	await(t, asked)
	if f.folder.Only(first).Start == nil {
		t.Fatal("it asked before the start was kept, and the answer can be too old")
	}
	f.pane.Shutdown()
	answer <- errors.New("Delegate was updated")
	f.leave()
	kept := f.folder.Only(first)
	if kept.Start != nil || len(f.starts) != 0 || kept.At(unsent.Place{Use: unsent.Brief}) == nil || kept.At(unsent.Place{Use: unsent.Budget}) == nil {
		t.Fatalf("%+v", kept)
	}
}

// It is no part of that start.
func TestGuidanceStaysWhileAStartIsHeld(t *testing.T) {
	shared := &unsentfolder.Folder{}
	kept := drafted("use tabs")
	kept.Start = &unsent.Start{TaskID: second, Brief: "theirs", Budget: "30m"}
	shared.Leave(first, kept)
	f, watch := window(t, shared)
	f.send(watch, finishes(true))
	f.press("tab", "tab")
	f.shows("> theirs")
	f.leave()
	if now := shared.Only(first); !now.Equal(kept) {
		t.Fatalf("%+v", now)
	}
}

// The first look after the failure can already find a folder that works again.
func TestTextBesideAnOperationThatCannotBeKeptIsKeptLater(t *testing.T) {
	for name, held := range map[string]unsent.Written{
		"message": sentElsewhere("use tabs"),
		"start":   {Start: &unsent.Start{TaskID: second, Budget: "30m"}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				shared := &unsentfolder.Folder{}
				shared.Leave(first, held)
				f, watch := window(t, shared)
				f.send(watch, working(color(4)), asks(color(4)))
				f.press("tab", "down", "down", "green", "esc")
				shared.Fail(errors.New("the disk is busy"))
				f.press("enter")
				f.settled()
				f.shows("the disk is busy")
				shared.Fail(nil)
				f.second()
				want := held
				want.Drafts = []unsent.Draft{{Place: unsent.Place{Use: unsent.Answer, Question: 4}, Text: "green"}}
				if kept := shared.Only(first); !kept.Equal(want) {
					t.Fatalf("%+v", kept)
				}
				saves := shared.Saves()
				f.second()
				if shared.Saves() != saves {
					t.Fatal("nothing changed, but it was kept again")
				}
			})
		})
	}
}

// The screen closes before it hears that its last save failed.
func TestClosingRepeatsASaveThatJustFailed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		shared := &unsentfolder.Folder{}
		f, watch := window(t, shared)
		f.send(watch, working())
		f.press("enter", "use tabs")
		shared.FailOnce(errors.New("the disk is busy"))
		f.until(func(message tea.Msg) bool { _, is := message.(due); return is })
		synctest.Wait()
		if len(f.messages) != 1 || !shared.Only(first).Empty() {
			t.Fatalf("the save did not fail: %+v", shared.Only(first))
		}
		f.leave()
		if kept := shared.Only(first); !kept.Equal(drafted("use tabs")) {
			t.Fatalf("%+v", kept)
		}
		if failed := f.tracker.Snapshot().Completed; len(failed) != 0 {
			t.Fatalf("the end reports text that was kept: %+v", failed)
		}
	})
}

func TestClosingReportsTextThatCannotBeKept(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		shared := &unsentfolder.Folder{}
		f, watch := window(t, shared)
		f.send(watch, working())
		f.press("enter", "use tabs")
		shared.Fail(errors.New("the disk is full"))
		f.until(func(message tea.Msg) bool { _, is := message.(due); return is })
		synctest.Wait()
		f.leave()
		if failed := f.tracker.Snapshot().Completed; len(failed) != 1 {
			t.Fatalf("the end reports %+v", failed)
		}
	})
}

// The task can take longer than a second. Nothing waits to be kept by then.
func TestAnEndThatCannotBeKeptIsKeptLater(t *testing.T) {
	for name, operate := range map[string]func(f *fixture, watch *watched, fail func()){
		"message": func(f *fixture, watch *watched, fail func()) {
			f.send(watch, working())
			f.press("enter", "use tabs", "enter")
			await(f.t, f.saves)
			fail()
			f.answer(delivery("accepted"))
		},
		"start": func(f *fixture, watch *watched, fail func()) {
			f.send(watch, finishes(true))
			f.press("enter", "go on", "enter", "30m", "enter", "enter")
			f.start(func(a app.Arguments) app.OperationResult {
				fail()
				return created(a.SuccessorTaskID)
			})
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				shared := &unsentfolder.Folder{}
				f, watch := window(t, shared)
				operate(f, watch, func() {
					f.second()
					shared.FailOnce(errors.New("the disk is busy"))
				})
				f.settled()
				if shared.Only(first).Empty() {
					t.Fatal("the end was kept at once")
				}
				f.second()
				if kept := shared.Only(first); !kept.Empty() {
					t.Fatalf("%+v", kept)
				}
			})
		})
	}
}

func TestGuidanceThatDidNotStartATaskIsGuidanceAgain(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, working())
	f.press("enter", "use tabs")
	f.send(watch, finishes(true))
	f.press("tab", "enter", "30m", "enter", "enter")
	a := f.start(func(app.Arguments) app.OperationResult {
		return app.OperationResult{Response: controlresponse.Envelope{TaskRecord: "not_created"}, Err: errors.New("busy")}
	})
	f.leave()
	want := drafted("use tabs")
	want.Drafts = append(want.Drafts, unsent.Draft{Place: unsent.Place{Use: unsent.Budget}, Text: "30m"})
	if kept := f.folder.Only(first); string(a.BriefBytes) != "use tabs" || !kept.Equal(want) {
		t.Fatalf("started with %q, kept %+v", a.BriefBytes, kept)
	}
}

// The screen closes before the message could not be kept. Its last step keeps
// everything then, also what was written beside it.
func TestClosingBeforeAMessageFailsKeepsEveryText(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		shared := &unsentfolder.Folder{}
		f, watch := window(t, shared)
		f.send(watch, working(color(4)), asks(color(4)))
		f.press("tab", "down", "down", "green", "esc", "tab", "tab", "use tabs")
		shared.Fail(errors.New("the disk is busy"))
		reached, release := shared.Busy()
		f.press("enter")
		await(t, reached)
		f.pane.Shutdown()
		shared.FailOnce(errors.New("the disk is busy"))
		release()
		f.leave()
		want := drafted("use tabs")
		want.Drafts = append(want.Drafts, unsent.Draft{Place: unsent.Place{Use: unsent.Answer, Question: 4}, Text: "green"})
		if kept := shared.Only(first); len(f.saves) != 0 || !kept.Equal(want) {
			t.Fatalf("%d sent, %+v kept", len(f.saves), kept)
		}
	})
}

// A message that is refused late brings its text back. It must not become the
// brief of a task that the person has confirmed without it.
func TestATaskStartsOnlyWithTheBriefThatWasShown(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, working())
	f.press("enter", "use tabs", "enter")
	await(t, f.saves)
	f.send(watch, finishes(true))
	f.press("esc", "tab", "enter", "30m ", "enter")
	f.shows("time limit of 30m")
	f.answer(fault("interaction_closed"))
	f.shows("Not sent", "> use tabs")
	f.press("enter")
	if len(f.starts) != 0 {
		t.Fatal("a task started with a text that was not accepted")
	}
	f.press("enter", "enter")
	if a := f.start(func(a app.Arguments) app.OperationResult { return created(a.SuccessorTaskID) }); string(a.BriefBytes) != "use tabs" || a.Config.Budget != "30m" {
		t.Fatalf("started with %q, %q", a.BriefBytes, a.Config.Budget)
	}
	f.watching()
}

// The folder still holds the message or the start then. What replaces it there
// comes before anything else runs, so nothing runs twice after a crash.
func TestARefusalThatCannotBeKeptGivesTheTextBack(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, working())
	f.press("enter", "use tabs", "enter")
	sent := await(t, f.saves)
	f.folder.Fail(errors.New("the disk is full"))
	f.answer(fault("interaction_unavailable"))
	f.shows("Not sent: why interaction_unavailable", "> use tabs")
	f.press("enter")
	f.until(func(message tea.Msg) bool { _, is := message.(saved); return is })
	f.shows("Not sent: the disk is full", "> use tabs")
	f.folder.Fail(nil)
	f.press("enter")
	again := await(t, f.saves)
	if held := f.folder.Only(first).Letter; again.Message.ID == sent.Message.ID || held == nil || held.Message.ID != again.Message.ID {
		t.Fatalf("sent %+v, kept %+v", again, held)
	}
	f.answer(delivery("accepted"))
	if kept := f.folder.Only(first); !kept.Empty() {
		t.Fatalf("%+v", kept)
	}
}

func TestAStartThatIsGivenUpIsADraftAgain(t *testing.T) {
	shared := &unsentfolder.Folder{}
	kept := drafted("use tabs")
	kept.Start = &unsent.Start{TaskID: second, Brief: "go on", Budget: "30m"}
	shared.Leave(first, kept)
	f, watch := window(t, shared)
	f.send(watch, finishes(true))
	f.press("tab", "tab")
	f.shows("> go on")
	f.press("ctrl+x")
	f.shows("Given up: task "+second, "> go on")
	f.press("!", "enter")
	f.shows("> 30m")
	f.leave()
	want := unsent.Written{Drafts: []unsent.Draft{{Place: unsent.Place{Use: unsent.Brief}, Text: "go on!"}, {Place: unsent.Place{Use: unsent.Budget}, Text: "30m"}, kept.Drafts[0]}}
	if now := shared.Only(first); !now.Equal(want) {
		t.Fatalf("%+v", now)
	}
}
