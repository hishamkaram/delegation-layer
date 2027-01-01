package attach

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/input"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentview"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/unsentfolder"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/diagnostics"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/host"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
)

const task = "0123456789abcdef0123456789abcdef"

// backend follows a working task until the watch stops, and holds a save until
// it is released. A failure ends the watch before anything is known.
type backend struct {
	failure *record.Error
	saves   chan struct{}
	release chan record.Submission
	// over ends the task at once in a way that can be continued.
	over   bool
	starts chan string
	// stopped holds a watch that was told to stop until it is closed.
	stopped chan struct{}
	folder  *unsentfolder.Folder
}

func (b backend) Attach(ctx context.Context, a app.Arguments, opened func(app.Opening), emit attach.Emit) app.Attached {
	if b.failure != nil {
		return app.Attached{Exit: 1, Failure: b.failure}
	}
	opened(app.Opening{Unsent: b.folder.Window().Task(a.TaskID), Submit: func(context.Context, input.Line) record.Submission {
		b.saves <- struct{}{}
		return <-b.release
	}})
	if err := emit(record.Record{State: &record.State{Activity: activity.State{Name: activity.Working}, Accepts: []string{"watch", "reply", "steer"}}}); err != nil {
		return app.Attached{Exit: 1}
	}
	if b.over {
		if err := emit(record.Record{End: &record.End{Activity: activity.State{Name: activity.Ended}, Verdict: "committed", Continuation: &currentview.CurrentContinuation{Resumable: true}}}); err != nil {
			return app.Attached{Exit: 1}
		}
	}
	<-ctx.Done()
	if b.stopped != nil {
		<-b.stopped
	}
	return app.Attached{Exit: 1}
}

func (b backend) Continue(_ context.Context, a app.Arguments) app.OperationResult {
	b.starts <- a.TaskID
	return app.OperationResult{Response: controlresponse.Envelope{TaskRecord: "not_created"}, Err: errors.New("unexpected")}
}

type sitting struct {
	t        *testing.T
	screen   *screen
	tracker  *session.Tracker
	backend  backend
	messages chan tea.Msg
	// refused is why no task may be started here.
	refused error
}

func shown(t *testing.T, failure *record.Error) *sitting {
	t.Helper()
	return sits(t, backend{failure: failure})
}

func sits(t *testing.T, tasks backend) *sitting {
	t.Helper()
	tasks.saves, tasks.release, tasks.starts = make(chan struct{}, 1), make(chan record.Submission), make(chan string, 1)
	tasks.folder = &unsentfolder.Folder{}
	s := &sitting{t: t, tracker: session.New(context.Background()), messages: make(chan tea.Msg, 64), backend: tasks}
	s.screen = newScreen(task, options(s.backend, app.Arguments{Values: commandinput.Values{Root: "/state"}}, s.tracker, func(message tea.Msg) { s.messages <- message }, func() error { return nil }, func(string) error { return s.refused }), diagnostics.New())
	t.Cleanup(func() {
		s.tracker.Stop()
		ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
		defer cancel()
		if err := s.tracker.JoinReads(ctx); err != nil {
			t.Error(err)
		}
	})
	s.give(tea.WindowSizeMsg{Width: 80, Height: 24})
	s.give(s.screen.Init()())
	return s
}

// give returns whether the screen then ends.
func (s *sitting) give(message tea.Msg) (quit bool) {
	_, cmd := s.screen.Update(message)
	if cmd == nil {
		return false
	}
	// The blinking cursor also returns a command, which only an ending screen
	// may not.
	if !s.screen.closing {
		return false
	}
	_, quit = cmd().(tea.QuitMsg)
	return quit
}

// until gives the messages that arrive until the condition holds.
func (s *sitting) until(holds func(quit bool) bool) {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancel()
	for {
		select {
		case message := <-s.messages:
			if holds(s.give(message)) {
				return
			}
		case <-ctx.Done():
			s.t.Fatal("it never happened")
		}
	}
}

func ends(quit bool) bool { return quit }

func (s *sitting) working() {
	s.t.Helper()
	s.until(func(bool) bool { return s.screen.pane.Outcome().Shown })
}

func press(name rune, mod tea.KeyMod) tea.KeyPressMsg { return tea.KeyPressMsg{Code: name, Mod: mod} }

func TestEveryWayOutLeavesTheTaskRunning(t *testing.T) {
	for name, message := range map[string]tea.Msg{
		"q": press('q', 0), "esc": press(tea.KeyEscape, 0), "ctrl+c": press('c', tea.ModCtrl), "signal": host.Interrupted{},
	} {
		t.Run(name, func(t *testing.T) {
			stopped := make(chan struct{})
			s := sits(t, backend{stopped: stopped})
			s.working()
			ended := s.give(message)
			close(stopped)
			if ended {
				t.Fatal("it did not wait for the watch")
			}
			s.until(ends)
			want := conversation.Outcome{TaskID: task, Shown: true}
			if outcome := s.screen.pane.Outcome(); outcome != want || s.screen.Leaving() != (host.Leaving{}) {
				t.Fatalf("%+v", outcome)
			}
		})
	}
}

// Every orderly way out, and a terminal that broke, leave what was written.
func TestEveryWayOutKeepsWhatWasWritten(t *testing.T) {
	for name, leave := range map[string]func(*sitting){
		"ctrl+c": func(s *sitting) { s.give(press('c', tea.ModCtrl)); s.until(ends) },
		"signal": func(s *sitting) { s.give(host.Interrupted{}); s.until(ends) },
		"q":      func(s *sitting) { s.give(press(tea.KeyEscape, 0)); s.give(press('q', 0)); s.until(ends) },
		"broken": func(s *sitting) { s.screen.Shutdown(); s.tracker.Stop() },
	} {
		t.Run(name, func(t *testing.T) {
			s := shown(t, nil)
			s.working()
			s.give(press(tea.KeyEnter, 0))
			s.give(tea.KeyPressMsg{Code: 'x', Text: "x"})
			leave(s)
			ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
			defer cancel()
			if !s.tracker.Join(ctx) {
				t.Fatal("the last save never ended")
			}
			if completed := s.tracker.Snapshot().Completed; len(completed) != 0 {
				t.Fatalf("leaving would report a save that worked: %+v", completed)
			}
			if kept := s.backend.folder.Only(task); len(kept.Drafts) != 1 || kept.Drafts[0].Text != "x" {
				t.Fatalf("%+v", kept)
			}
		})
	}
}

func TestLeavingFinishesASaveUnlessThePersonForcesIt(t *testing.T) {
	for _, forced := range []bool{false, true} {
		s := shown(t, nil)
		s.working()
		for _, key := range []tea.KeyPressMsg{press(tea.KeyEnter, 0), {Code: 'x', Text: "x"}, press(tea.KeyEnter, 0)} {
			s.give(key)
		}
		<-s.backend.saves
		s.give(press('c', tea.ModCtrl))
		if !strings.Contains(s.screen.View().Content, "Waiting for") {
			t.Fatal(s.screen.View().Content)
		}
		if forced && (s.give(press('f', 0)) || !s.give(press(tea.KeyEnter, 0)) || !s.screen.Leaving().Forced) {
			t.Fatal("the person cannot stop waiting")
		}
		s.backend.release <- record.Submission{Error: &record.Error{Code: "interaction_unavailable", Message: "no"}}
		s.until(ends)
		if completed := s.tracker.Snapshot().Completed; len(completed) != 1 || completed[0].Err == nil {
			t.Fatalf("the refused message is not reported: %+v", completed)
		}
	}
}

func TestATaskThatCannotBeReadEndsTheScreen(t *testing.T) {
	s := shown(t, &record.Error{Message: "no such task"})
	s.until(ends)
	if outcome := s.screen.pane.Outcome(); outcome.Shown || outcome.Failure != "no such task" || outcome.Exit != 1 {
		t.Fatalf("%+v", outcome)
	}
}

func TestANewTaskStartsOnlyWhereThisProcessMayStartOne(t *testing.T) {
	s := sits(t, backend{over: true})
	s.until(func(bool) bool { return s.screen.pane.Outcome().Resumable })
	s.refused = errors.New("another installation runs tasks here")
	for _, key := range []tea.KeyPressMsg{press(tea.KeyEnter, 0), press(tea.KeyEnter, 0), {Code: '1', Text: "1"}, {Code: 'h', Text: "h"}, press(tea.KeyEnter, 0), press(tea.KeyEnter, 0)} {
		s.give(key)
	}
	shows := func(text string) func(bool) bool {
		return func(bool) bool {
			return strings.Contains(strings.Join(strings.Fields(s.screen.View().Content), " "), text)
		}
	}
	s.until(shows("Not started: another installation runs tasks here; run delegate"))
	if len(s.backend.starts) != 0 {
		t.Fatal("a task was started")
	}
	s.refused = nil
	s.give(press(tea.KeyEnter, 0))
	s.until(shows("Not started: unexpected"))
	if continued := <-s.backend.starts; continued != task {
		t.Fatalf("continued %s", continued)
	}
}

func TestSmallTerminalSaysSo(t *testing.T) {
	s := shown(t, nil)
	s.working()
	s.give(tea.WindowSizeMsg{Width: 20, Height: 8})
	if !strings.Contains(s.screen.View().Content, "too small") {
		t.Fatal(s.screen.View().Content)
	}
	// Text that nobody can see must not be written or sent.
	for _, name := range []rune{tea.KeyEnter, 'x', tea.KeyEnter} {
		s.give(press(name, 0))
	}
	s.give(tea.WindowSizeMsg{Width: 38, Height: 12})
	if view := s.screen.View().Content; !strings.Contains(view, "Task "+task) || !strings.Contains(view, "working") || !strings.Contains(view, "Enter write") {
		t.Fatal(view)
	}
	if len(s.backend.saves) != 0 {
		t.Fatal("hidden keys sent a message")
	}
	s.give(press(tea.KeyEnter, 0))
	s.give(tea.WindowSizeMsg{Width: 20, Height: 8})
	s.give(tea.PasteMsg{Content: "unseen"})
	s.give(tea.WindowSizeMsg{Width: 38, Height: 12})
	s.give(tea.PasteMsg{Content: "seen"})
	if view := s.screen.View().Content; strings.Contains(view, "unseen") || !strings.Contains(view, "seen") {
		t.Fatal(view)
	}
	s.give(tea.WindowSizeMsg{Width: 20, Height: 8})
	if s.give(press(tea.KeyEscape, 0)); !s.screen.closing {
		t.Fatal("Esc does not leave a small terminal")
	}
}
