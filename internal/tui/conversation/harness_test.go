package conversation

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/input"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentview"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/unsentfolder"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/following"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
)

var (
	first  = strings.Repeat("a", 32)
	second = strings.Repeat("b", 32)
)

// fixture stands in for the application. Each watch sends what the test gives
// it, and each save waits for the test's answer.
type fixture struct {
	t        *testing.T
	pane     *Pane
	tracker  *session.Tracker
	messages chan tea.Msg
	watches  chan *watched
	saves    chan input.Line
	answers  chan record.Submission
	starts   chan app.Arguments
	results  chan app.OperationResult
	folder   *unsentfolder.Folder
	process  *unsentfolder.Window
}

type watched struct {
	id      string
	records chan record.Record
	end     chan app.Attached
	stopped chan struct{}
}

func (f *fixture) Attach(ctx context.Context, a app.Arguments, opened func(app.Opening), emit attach.Emit) app.Attached {
	watch := &watched{id: a.TaskID, records: make(chan record.Record), end: make(chan app.Attached), stopped: make(chan struct{})}
	defer close(watch.stopped)
	opened(app.Opening{Unsent: f.process.Task(a.TaskID), Submit: func(_ context.Context, line input.Line) record.Submission {
		f.saves <- line
		return <-f.answers
	}})
	f.watches <- watch
	for {
		select {
		case sent := <-watch.records:
			if err := emit(sent); err != nil {
				return app.Attached{Exit: 1}
			}
		case result := <-watch.end:
			return result
		case <-ctx.Done():
			return app.Attached{Exit: 1, Failure: &record.Error{Message: "cancelled"}}
		}
	}
}

func (f *fixture) Continue(_ context.Context, a app.Arguments) app.OperationResult {
	f.starts <- a
	return <-f.results
}

func opened(t *testing.T) (*fixture, *watched) {
	t.Helper()
	return window(t, &unsentfolder.Folder{})
}

// window opens the first task over a folder that other windows may use too.
func window(t *testing.T, shared *unsentfolder.Folder) (*fixture, *watched) {
	t.Helper()
	f := entering(t, shared)
	return f, f.watching()
}

// entering begins to open the first task. The pane has not heard from it yet.
func entering(t *testing.T, shared *unsentfolder.Folder) *fixture {
	t.Helper()
	f := &fixture{
		t: t, folder: shared, process: shared.Window(), tracker: session.New(context.Background()), messages: make(chan tea.Msg, 256), watches: make(chan *watched, 8),
		saves: make(chan input.Line, 8), answers: make(chan record.Submission), starts: make(chan app.Arguments, 8), results: make(chan app.OperationResult),
	}
	f.pane = New(Options{Backend: f, Tracker: f.tracker, Publish: func(message tea.Msg) { f.messages <- message }, Base: app.Arguments{Values: commandinput.Values{Root: "/state"}}, Author: "tui"})
	t.Cleanup(func() {
		f.tracker.Stop()
		ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
		defer cancel()
		if err := f.tracker.JoinReads(ctx); err != nil {
			t.Error(err)
		}
	})
	f.pane.Resize(80, 24)
	f.pane.Open(first)
	return f
}

// await takes one value that other goroutines bring.
func await[T any](t *testing.T, from <-chan T) T {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancel()
	select {
	case value := <-from:
		return value
	case <-ctx.Done():
		t.Fatal("nothing arrived")
		panic("unreachable")
	}
}

// watching returns the watch that began, once the pane can send through it.
func (f *fixture) watching() *watched {
	f.t.Helper()
	watch := await(f.t, f.watches)
	f.until(func(message tea.Msg) bool { _, is := message.(following.Opened); return is })
	return watch
}

// until gives the pane its messages up to the awaited one.
func (f *fixture) until(awaited func(tea.Msg) bool) {
	f.t.Helper()
	for {
		message := await(f.t, f.messages)
		if !f.pane.Update(message) {
			f.t.Fatalf("the pane does not know its own %T", message)
		}
		if awaited(message) {
			return
		}
	}
}

// send brings records to the pane and waits until it has read them.
func (f *fixture) send(watch *watched, records ...record.Record) {
	f.t.Helper()
	go func() {
		for _, sent := range records {
			watch.records <- sent
		}
	}()
	left := len(records)
	f.until(func(message tea.Msg) bool {
		if batch, is := message.(following.Batch); is {
			left -= len(batch.Records)
		}
		return left == 0
	})
}

func (f *fixture) answer(answer record.Submission) {
	f.t.Helper()
	f.answers <- answer
	f.until(func(message tea.Msg) bool { _, is := message.(saved); return is })
}

func (f *fixture) press(names ...string) {
	f.t.Helper()
	keys := map[string]tea.KeyPressMsg{
		"enter": {Code: tea.KeyEnter}, "esc": {Code: tea.KeyEscape}, "tab": {Code: tea.KeyTab}, "up": {Code: tea.KeyUp}, "down": {Code: tea.KeyDown},
		"space": {Code: tea.KeySpace, Text: " "}, "ctrl+b": {Code: 'b', Mod: tea.ModCtrl}, "ctrl+j": {Code: 'j', Mod: tea.ModCtrl},
		"ctrl+x": {Code: 'x', Mod: tea.ModCtrl},
	}
	for _, name := range names {
		key, named := keys[name]
		if named {
			f.pane.Key(key)
			continue
		}
		for _, letter := range name {
			f.pane.Key(tea.KeyPressMsg{Code: letter, Text: string(letter)})
		}
	}
}

func (f *fixture) screen() string { return ansi.Strip(f.pane.View()) }

func (f *fixture) shows(wanted ...string) {
	f.t.Helper()
	flat := strings.Join(strings.Fields(f.screen()), " ")
	for _, text := range wanted {
		if !strings.Contains(flat, text) {
			f.t.Fatalf("the screen does not show %q:\n%s", text, f.screen())
		}
	}
}

func color(sequence uint64) taskinteraction.InteractionRequest {
	return taskinteraction.InteractionRequest{ID: "r", Sequence: sequence, Questions: []taskinteraction.InteractionQuestion{{ID: "color", Text: "Which color?", Options: []string{"blue", "red"}, FreeText: true}}}
}

func working(open ...taskinteraction.InteractionRequest) record.Record {
	name := activity.Working
	if len(open) > 0 {
		name = activity.WaitingForYou
	}
	return record.Record{State: &record.State{Activity: activity.State{Name: name}, Accepts: []string{"watch", "reply", "steer"}, Questions: open}}
}

func asks(request taskinteraction.InteractionRequest) record.Record {
	return record.Record{Question: &record.Question{Sequence: request.Sequence, InteractionRequest: request}}
}

func says(text string) record.Record {
	return record.Record{Output: &display.Output{Text: &display.Text{Item: "1", Mode: display.Append, Part: 1, Text: text}}}
}

func finishes(resumable bool) record.Record {
	return record.Record{End: &record.End{Activity: activity.State{Name: activity.Ended}, Verdict: "committed", Continuation: &currentview.CurrentContinuation{Resumable: resumable, Reason: "no session"}}}
}

func delivery(state string) record.Submission {
	return record.Submission{Delivery: &taskinteraction.InteractionDelivery{State: state}}
}

func fault(code string) record.Submission {
	return record.Submission{Error: &record.Error{Code: code, Message: "why " + code}}
}
