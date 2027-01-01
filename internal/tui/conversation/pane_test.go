package conversation

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/hishamkaram/delegation-layer/internal/app"
	watching "github.com/hishamkaram/delegation-layer/internal/app/attachcommand/watch"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/input"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/resumption"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/following"
)

func TestAQuestionIsAnsweredOnceWithWhatWasPicked(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, working(color(4)), asks(color(4)))
	f.shows("waiting for you · 1 to answer", "Which color?", "Enter answer")
	f.press("enter", "down", "enter", "enter", "enter")
	line := await(t, f.saves)
	if line.QuestionSequence != 4 || line.Message.RequestID != "r" || line.Message.Author != "tui" || !reflect.DeepEqual(line.Message.Answers, map[string][]string{"color": {"red"}}) {
		t.Fatalf("%+v", line)
	}
	f.answer(delivery("queued"))
	if len(f.saves) != 0 {
		t.Fatal("more than one Enter sent more than one answer")
	}
	// The records still show the question as open.
	f.press("enter")
	if f.pane.mode != guiding {
		t.Fatal("an answered question can be answered again")
	}
}

func TestAnUnclearSaveIsRepeatedAsItWas(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, working())
	f.press("enter", "use", "ctrl+j", "tabs", "enter")
	sent := await(t, f.saves)
	f.answer(fault("observation_failed"))
	f.shows("may or may not be saved (why observation_failed)")
	f.press("more")
	f.pane.Paste("pasted")
	if text := f.pane.editor.Text(); text != "use\ntabs" {
		t.Fatalf("the text on its way became %q", text)
	}
	if len(f.pane.open) != 1 || len(f.tracker.Snapshot().Completed) != 1 {
		t.Fatal("nothing remembers the open message")
	}
	f.press("enter")
	if again := await(t, f.saves); !reflect.DeepEqual(again, sent) || sent.Message.Text != "use\ntabs" {
		t.Fatalf("sent %+v, then %+v", sent, again)
	}
	f.answer(fault("cancelled"))
	// The task's own records are proof.
	message := sent.Message
	f.send(watch, record.Record{Message: &record.Message{Sequence: 1, InteractionMessage: message}})
	if len(f.pane.open) != 0 || len(f.tracker.Snapshot().Completed) != 0 || f.pane.editor.Text() != "" {
		t.Fatalf("the message is not settled:\n%s", f.screen())
	}
	f.shows("Guidance from tui", "use tabs")
}

// Until an unclear message is settled, the task takes no other from here. So the
// person must be able to settle it, also when its question or task is over.
func TestAnUnclearMessageCanAlwaysBeSettled(t *testing.T) {
	asked := []record.Record{working(color(4)), asks(color(4))}
	for name, test := range map[string]struct {
		opening []record.Record
		write   []string
		after   func(f *fixture, watch *watched)
	}{
		"left, then the question closed": {asked, []string{"enter", "enter"}, func(f *fixture, watch *watched) {
			f.press("esc")
			f.send(watch, working())
		}},
		"the question closed, then left": {asked, []string{"enter", "enter"}, func(f *fixture, watch *watched) {
			f.send(watch, working())
			f.shows("the question is closed", "Press Enter to send exactly the same message again", "Enter send the same again")
			f.press("esc")
		}},
		"another task and back": {asked, []string{"enter", "enter"}, func(f *fixture, _ *watched) {
			f.pane.Open(second)
			f.watching()
			f.pane.Open(first)
			f.send(f.watching(), working())
		}},
		"the task ended": {[]record.Record{working()}, []string{"enter", "use tabs", "enter"}, func(f *fixture, watch *watched) {
			f.press("esc")
			f.send(watch, finishes(true))
			f.press("tab")
			f.shows("Continue in a new task", "Press Esc until nothing is being written and then Enter to send exactly the same message again")
			if text := f.pane.editor.Text(); text != "" {
				f.t.Fatalf("a message that may be saved also became the brief %q", text)
			}
			f.press("esc")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			f, watch := opened(t)
			f.send(watch, test.opening...)
			f.press(test.write...)
			sent := await(t, f.saves)
			f.answer(fault("control_busy"))
			test.after(f, watch)
			f.shows("Press Enter to send exactly the same message again", "Enter send the same again")
			f.press("enter")
			if again := await(t, f.saves); !reflect.DeepEqual(again, sent) {
				t.Fatalf("sent %+v, then %+v", sent, again)
			}
			f.answer(fault("interaction_closed"))
			f.shows("Not sent: why interaction_closed")
			if _, _, _, held := f.pane.outbox.Held(first); held || len(f.tracker.Snapshot().Completed) != 0 {
				t.Fatal("the message is not settled")
			}
		})
	}
}

func TestARefusedMessageKeepsItsText(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, working())
	f.press("enter", "use tabs", "enter")
	sent := await(t, f.saves)
	f.answer(fault("interaction_unavailable"))
	f.shows("Not sent: why interaction_unavailable", "use tabs")
	f.press("enter")
	if again := await(t, f.saves); again.Message.ID == sent.Message.ID || again.Message.Text != "use tabs" {
		t.Fatalf("%+v", again)
	}
	f.answer(delivery("queued"))
	f.press("enter")
	f.shows("Nothing is written yet")
}

func TestDraftsStayWithTheirTasks(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, working(color(4)), asks(color(4)))
	f.press("enter", "down", "down", "teal", "esc", "tab", "tab", "use tabs")
	f.pane.Open(second)
	other := f.watching()
	await(t, watch.stopped)
	f.send(other, working())
	f.press("enter", "other")
	f.pane.Update(following.Batch{Watch: 1, Records: []record.Record{says("late")}})
	if strings.Contains(f.screen(), "late") || strings.Contains(f.screen(), "use tabs") {
		t.Fatalf("one task shows in another:\n%s", f.screen())
	}
	f.pane.Open(first)
	back := f.watching()
	f.send(back, working(color(4)), asks(color(4)))
	f.press("enter", "down", "down")
	f.shows("teal")
	f.press("tab")
	f.shows("use tabs")
	f.press("esc", "enter", "down", "down", "enter")
	if line := await(t, f.saves); line.Message.Answers["color"][0] != "teal" {
		t.Fatalf("%+v", line)
	}
	f.answer(delivery("queued"))
	f.press("tab")
	f.shows("use tabs")
}

func TestASaveOutlivesTheSwitchToAnotherTask(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, working())
	f.press("enter", "use tabs", "enter")
	await(t, f.saves)
	f.pane.Open(second)
	f.watching()
	f.answer(fault("interaction_unavailable"))
	if strings.Contains(f.screen(), "Not sent") {
		t.Fatalf("the refusal shows at the wrong task:\n%s", f.screen())
	}
	f.pane.Open(first)
	back := f.watching()
	f.send(back, working())
	f.shows("Not sent")
	f.press("enter")
	f.shows("use tabs")
}

func TestASavedMessageLeavesTheTextOfAnotherTask(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, working())
	f.press("enter", "use tabs", "enter")
	await(t, f.saves)
	f.pane.Open(second)
	f.send(f.watching(), working())
	f.press("enter", "other")
	f.answer(delivery("queued"))
	if text := f.pane.editor.Text(); text != "other" {
		t.Fatalf("the text for the other task became %q", text)
	}
}

func TestANewQuestionDoesNotTakeTheKeys(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, working())
	f.press("enter", "use ")
	f.send(watch, working(color(4)), asks(color(4)))
	f.press("tabs")
	if f.pane.mode != guiding || f.pane.editor.Text() != "use tabs" {
		t.Fatalf("mode %d, text %q", f.pane.mode, f.pane.editor.Text())
	}
	f.shows("1 to answer")
}

func TestAClosedQuestionTakesNoAnswer(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, working(color(4)), asks(color(4)))
	f.press("enter", "down", "down", "teal")
	// The provider asks again with the same ID.
	f.send(watch, working(color(9)), asks(color(9)))
	f.press("enter")
	f.shows("takes no answer any more", "teal", "Esc drop the answer")
	if len(f.saves) != 0 {
		t.Fatal("the answer went to the newer question")
	}
	f.press("esc", "enter", "down", "down")
	if text := f.pane.editor.Text(); text != "" {
		t.Fatalf("the newer question starts with %q", text)
	}
	f.press("enter")
	f.shows("this question needs an answer")
}

func created(id string) app.OperationResult {
	return app.OperationResult{Response: controlresponse.Envelope{TaskID: id, TaskRecord: "created"}}
}

func (f *fixture) start(result func(a app.Arguments) app.OperationResult) app.Arguments {
	f.t.Helper()
	a := await(f.t, f.starts)
	f.results <- result(a)
	f.until(func(message tea.Msg) bool { _, is := message.(started); return is })
	return a
}

func TestAFinishedTaskContinuesOnce(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, working())
	f.press("enter", "and the tests")
	f.send(watch, finishes(true))
	f.shows("Tab continue in a new task · Esc back")
	f.press("enter")
	f.shows("Not sent. The task has ended. Press Tab to continue it in a new task.")
	f.press("tab")
	// Guidance that came too late is the start of the new brief.
	f.shows("ended · result verified", "Continue in a new task", "and the tests")
	f.press("enter", "enter")
	f.shows("needs a time limit")
	f.press("30m", "enter")
	f.shows("time limit of 30m")
	f.press("enter", "enter", "enter")
	a := f.start(func(app.Arguments) app.OperationResult {
		return app.OperationResult{Response: controlresponse.Envelope{TaskRecord: "not_created"}, Err: errors.New("the machine is busy")}
	})
	if a.TaskID != first || a.Root != "/state" || string(a.BriefBytes) != "and the tests" || a.Config.Budget != "30m" || !a.InteractionOmitted {
		t.Fatalf("%+v", a.Values)
	}
	f.shows("Not started: the machine is busy")
	f.press("enter")
	next := f.start(func(a app.Arguments) app.OperationResult { return created(a.SuccessorTaskID) })
	if len(f.starts) != 0 || next.SuccessorTaskID == a.SuccessorTaskID || f.pane.TaskID() != next.SuccessorTaskID {
		t.Fatalf("%d more starts, open %s", len(f.starts), f.pane.TaskID())
	}
	if watch := f.watching(); watch.id != next.SuccessorTaskID {
		t.Fatalf("follows %s", watch.id)
	}
}

func TestAnUnclearStartStartsNothingElse(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, finishes(true))
	f.press("enter", "enter", "unlimited", "enter", "enter")
	a := f.start(func(app.Arguments) app.OperationResult {
		return app.OperationResult{Response: controlresponse.Envelope{TaskRecord: "unknown"}, Err: errors.New("lost")}
	})
	if a.BriefBytes != nil {
		t.Fatalf("an empty brief was sent as %q", a.BriefBytes)
	}
	f.pane.Resize(150, 24)
	f.shows("may or may not exist (lost)", "delegate --root /state status "+a.SuccessorTaskID+" --json")
	f.press("esc", "tab", "tab", "tab", "tab")
	if len(f.starts) != 0 || len(f.pane.open) != 1 || f.pane.TaskID() != first {
		t.Fatal("another task was started")
	}
	f.press("enter", "enter")
	again := f.start(func(app.Arguments) app.OperationResult {
		return app.OperationResult{Response: controlresponse.Envelope{TaskRecord: "not_created"}, Err: errors.New("busy")}
	})
	if again.SuccessorTaskID != a.SuccessorTaskID || again.Config.Budget != "unlimited" || len(f.starts) != 0 {
		t.Fatalf("another start: %+v", again.Values)
	}
	f.shows("may or may not exist (busy)")
	f.press("enter")
	f.start(func(a app.Arguments) app.OperationResult { return created(a.SuccessorTaskID) })
	if f.pane.TaskID() != a.SuccessorTaskID || len(f.pane.open) != 0 {
		t.Fatalf("shows %s", f.pane.TaskID())
	}
	f.watching()
}

func TestAnUnclearStartCanBeGivenUp(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, finishes(true))
	f.press("enter", "and the tests", "enter", "30m", "enter", "enter")
	a := f.start(func(app.Arguments) app.OperationResult {
		return app.OperationResult{Response: controlresponse.Envelope{TaskRecord: "unknown"}, Err: errors.New("lost")}
	})
	f.press("ctrl+x")
	f.shows("Given up: task " + a.SuccessorTaskID)
	f.press("enter")
	next := f.start(func(a app.Arguments) app.OperationResult { return created(a.SuccessorTaskID) })
	if next.SuccessorTaskID == a.SuccessorTaskID || string(next.BriefBytes) != "and the tests" || next.Config.Budget != "30m" {
		t.Fatalf("%+v", next.Values)
	}
	f.watching()
}

func TestAProcessThatMustNotContinueSaysHow(t *testing.T) {
	f, watch := opened(t)
	f.pane.options.MayContinue = func(_ context.Context, id string) error {
		return fmt.Errorf("run delegate continue --task %s", id)
	}
	f.send(watch, finishes(true))
	f.press("enter", "enter", "30m", "enter", "enter")
	f.until(func(message tea.Msg) bool { _, is := message.(started); return is })
	f.shows("Not started: run delegate continue --task " + first)
	if len(f.starts) != 0 {
		t.Fatal("it started a task")
	}
}

func TestNothingIsWrittenWhereNothingMayBe(t *testing.T) {
	f, watch := opened(t)
	refused := errors.New("the state root changed")
	f.pane.options.MayWrite = func() error { return refused }
	f.send(watch, working())
	f.press("enter", "use tabs", "enter")
	f.shows("Not sent: the state root changed", "use tabs")
	f.send(watch, finishes(true))
	f.press("tab", "enter", "30m", "enter", "enter")
	f.shows("Not started: the state root changed")
	if len(f.saves) != 0 || len(f.starts) != 0 {
		t.Fatal("something was written")
	}
	refused = nil
	f.pane.restartRequired = true
	f.press("enter")
	f.shows("an earlier cleanup is not finished")
	if len(f.starts) != 0 {
		t.Fatal("a task was started after a failed cleanup")
	}
}

func TestAnUnclearMessageIsNotRepeatedWhereNothingMayBeWritten(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, working())
	f.press("enter", "use tabs", "enter")
	sent := await(t, f.saves)
	f.answer(fault("observation_failed"))
	refused := errors.New("the state root changed")
	f.pane.options.MayWrite = func() error { return refused }
	f.press("enter")
	f.shows("Not sent: the state root changed", "use tabs")
	refused = nil
	f.press("enter")
	if again := await(t, f.saves); !reflect.DeepEqual(again, sent) {
		t.Fatalf("sent %+v, then %+v", sent, again)
	}
	if len(f.saves) != 0 {
		t.Fatal("it was written although nothing may be")
	}
	f.answer(delivery("queued"))
}

func TestTheEndOfTheWatchGivesTheExitStatus(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, working())
	failure, exit := watching.Describe(first, &attach.StoppedError{CollectRequired: true})
	watch.end <- app.Attached{Exit: exit, Failure: failure}
	f.until(func(message tea.Msg) bool { _, is := message.(following.Ended); return is })
	f.shows("no longer followed", "Following stopped: the task's output is saved but its result was never published. Collect the task to save its result.")
	f.pane.Shutdown()
	if outcome := f.pane.Outcome(); outcome != (Outcome{TaskID: first, Shown: true, Collect: true, Exit: 3, Failure: failure.Message}) {
		t.Fatalf("%+v", outcome)
	}
}

func TestAnEndedWatchCanBeOpenedAgain(t *testing.T) {
	f, watch := opened(t)
	watch.end <- app.Attached{Exit: 1, Failure: &record.Error{Message: "unreadable"}}
	f.until(func(message tea.Msg) bool { _, is := message.(following.Ended); return is })
	f.pane.Open(first)
	f.watching()
	if outcome := f.pane.Outcome(); outcome != (Outcome{TaskID: first}) {
		t.Fatalf("a new watch keeps the old status: %+v", outcome)
	}
}

func TestAConversationThatEndedStaysWhereItIsRead(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, working(), says("the answer"), finishes(true))
	watch.end <- app.Attached{}
	f.until(func(message tea.Msg) bool { _, is := message.(following.Ended); return is })
	f.pane.Open(first)
	f.shows("the answer", "result verified")
	if len(f.watches) != 0 {
		t.Fatal("the task was read again")
	}
}

// Only the start can tell when the runner lets go, so it decides.
func TestATaskThatItsRunnerStillHoldsCanBeContinued(t *testing.T) {
	f, watch := opened(t)
	held := finishes(false)
	held.End.Continuation.Reason = resumption.RunnerActive
	f.send(watch, working(), held)
	f.shows("Enter continue")
	if !f.pane.Outcome().Resumable {
		t.Fatal("leaving does not say how to continue")
	}
}

// What could have reached one task must never reach another.
func TestALateConnectionIsNotUsedForAnotherTask(t *testing.T) {
	f, watch := opened(t)
	late := following.Opened{Watch: f.pane.watch, Submit: func(context.Context, input.Line) record.Submission {
		t.Error("the message went to the earlier task")
		return delivery("queued")
	}}
	f.pane.Open(second)
	other := f.watching()
	await(t, watch.stopped)
	f.send(other, working())
	f.pane.Update(late)
	f.press("enter", "use tabs", "enter")
	await(t, f.saves)
	f.answer(delivery("queued"))
}

// A repeated save that succeeds settles the unclear one before it, also while
// the screen closes.
func TestLeavingReportsOnlyWhatIsNotSettled(t *testing.T) {
	for _, last := range []record.Submission{delivery("queued"), fault("interaction_closed")} {
		f, watch := opened(t)
		f.send(watch, working())
		f.press("enter", "use tabs", "enter")
		await(t, f.saves)
		f.answer(fault("observation_failed"))
		f.press("enter")
		await(t, f.saves)
		f.pane.Shutdown()
		f.answer(last)
		completed := f.tracker.Snapshot().Completed
		if len(completed) != 1 || (completed[0].Err == nil) != (last.Error == nil) {
			t.Fatalf("%+v leaves %+v", last, completed)
		}
	}
}

// A task that was continued is not offered again, also if that is only known
// after the person left.
func TestLeavingDuringAStartNamesTheRightTask(t *testing.T) {
	for _, answer := range []string{"created", "not_created", "unknown"} {
		f, watch := opened(t)
		f.send(watch, working(), finishes(true))
		f.press("enter", "enter", "unlimited", "enter", "enter")
		f.pane.Shutdown()
		if f.pane.Outcome().Resumable {
			t.Fatal("a task that is being continued is offered")
		}
		a := f.start(func(app.Arguments) app.OperationResult {
			result := app.OperationResult{Response: controlresponse.Envelope{TaskRecord: answer}}
			if answer != "created" {
				result.Err = errors.New("lost")
			}
			return result
		})
		want := map[string]Outcome{
			"created":     {TaskID: a.SuccessorTaskID},
			"not_created": {TaskID: first, Shown: true, Ended: true, Resumable: true},
			"unknown":     {TaskID: first, Shown: true, Ended: true},
		}[answer]
		if outcome := f.pane.Outcome(); outcome != want {
			t.Errorf("%s: %+v, want %+v", answer, outcome, want)
		}
	}
}

func TestLeavingKeepsTheSaveAndReportsIt(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, working())
	f.press("enter", "use tabs", "enter")
	await(t, f.saves)
	f.pane.Shutdown()
	f.tracker.Stop()
	await(t, watch.stopped)
	f.answer(fault("observation_failed"))
	if completed := f.tracker.Snapshot().Completed; len(f.pane.open) != 1 || len(completed) != 1 || completed[0].Err == nil {
		t.Fatalf("%+v", completed)
	}
}

func TestOneKeyLeavesAndTheTaskIsNotTouched(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, working(), finishes(false))
	if f.pane.Key(tea.KeyPressMsg{Code: tea.KeyEnter}) {
		t.Fatal("Enter left the pane")
	}
	f.shows("cannot be continued: no session")
	if !f.pane.Key(tea.KeyPressMsg{Code: tea.KeyEscape}) {
		t.Fatal("Esc did not leave the pane")
	}
}

func TestEveryStateFitsASmallScreen(t *testing.T) {
	hostile := "\x1b[31mred\x1b]0;title\x07 \x9b2J 你好👩‍👩‍👧 " + strings.Repeat("long text ", 200)
	big := taskinteraction.InteractionRequest{ID: "r", Sequence: 4, Dismissible: true, Questions: []taskinteraction.InteractionQuestion{
		{ID: "1", Text: hostile, Options: []string{hostile + "1", hostile + "2"}, Multiple: true, FreeText: true, Optional: true}, {ID: "2", Text: "More?", FreeText: true},
	}}
	f, watch := opened(t)
	f.send(watch, working(big), asks(big), says(hostile))
	fits := func(step string) {
		t.Helper()
		for _, size := range [][2]int{{120, 40}, {38, 10}, {38, 6}, {20, 4}} {
			f.pane.Resize(size[0], size[1])
			lines := strings.Split(f.pane.View(), "\n")
			if len(lines) != size[1] {
				t.Fatalf("%s at %v has %d rows:\n%s", step, size, len(lines), f.screen())
			}
			for _, line := range lines {
				if ansi.StringWidth(line) > size[0] || strings.ContainsAny(ansi.Strip(line), "\x1b\x07\u009b") {
					t.Fatalf("%s at %v: %q", step, size, line)
				}
			}
		}
	}
	fits("reading")
	f.press("enter")
	fits("a choice")
	f.pane.Resize(38, 10)
	for row := range 6 {
		if _, at := f.pane.task.panel.Selected(); at != row {
			t.Fatalf("row %d is selected, want %d", at, row)
		}
		if !strings.Contains(f.screen(), "\n> ") {
			t.Fatalf("row %d is not in view:\n%s", row, f.screen())
		}
		fits(fmt.Sprint("row ", row))
		f.press("down")
	}
	f.press("tab")
	f.pane.Paste(strings.Repeat("a line\n", 50))
	fits("a long draft")
	f.press("enter")
	await(t, f.saves)
	f.answer(fault("observation_failed"))
	fits("an unclear save")
}

// What happens to a text and what may be written must be readable on the smallest
// screen: 38x11 below the title of attach, and 36x5 inside the frame of the
// workbench.
func TestTheSmallestScreenSaysWhatHappensToAText(t *testing.T) {
	const stored = "Kept by the task and the provider."
	for _, size := range [][2]int{{38, 11}, {36, 5}} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			f, watch := opened(t)
			f.send(watch, working(color(4)), asks(color(4)))
			f.pane.Resize(size[0], size[1])
			f.press("enter", "down", "down")
			f.shows("Answer", stored)
			f.press("esc", "tab", "tab")
			f.shows("Guidance as", stored)
			f.press("esc")
			f.send(watch, finishes(true))
			f.press("enter")
			f.shows("Continue in a new task", "Empty: the same brief again.")
			f.press("enter")
			f.shows("Continue in a new task", "Time limit: 30m, 2h or unlimited.")
		})
	}
}

// The note never takes a row from what is read, and stands beside the label where
// there is room for both.
func TestALowScreenKeepsTheNoteInOneRow(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, working(), says("newest"))
	f.press("enter")
	for _, size := range [][2]int{{36, 5}, {78, 5}} {
		f.pane.Resize(size[0], size[1])
		f.shows("newest", "Guidance as", "Kept by the task and the provider.")
	}
	f.shows("What the task should know. Kept by the task and the provider.")
	f.pane.Resize(78, 20)
	f.pane.Paste("typed")
	if screen := f.screen(); strings.Contains(screen, "Kept by") || !strings.Contains(screen, "typed") {
		t.Fatalf("the note stays beside a text:\n%s", screen)
	}
}

func TestAPasteNeverSends(t *testing.T) {
	f, watch := opened(t)
	f.send(watch, working())
	f.pane.Paste("lost\n")
	f.shows("Press Enter first")
	f.press("enter")
	f.pane.Paste("one\ntwo\n")
	if f.pane.editor.Text() != "one\ntwo\n" || len(f.saves) != 0 || len(f.tracker.Snapshot().Completed) != 0 {
		t.Fatalf("%q", f.pane.editor.Text())
	}
}
