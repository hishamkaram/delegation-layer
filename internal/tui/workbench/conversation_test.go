package workbench

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/input"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/currentview"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/unsentfolder"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uidefaults "github.com/hishamkaram/delegation-layer/internal/tui/ui/defaults"
)

var (
	taskA, taskB = strings.Repeat("a", 32), strings.Repeat("b", 32)
	elsewhere    = "remote:" + strings.Repeat("c", 32)
)

type sent struct {
	task string
	line input.Line
}

// desk is a workbench over tasks that each wait for an answer.
type desk struct {
	t        *testing.T
	model    *model
	tracker  *session.Tracker
	messages chan tea.Msg
	followed chan string
	left     chan string
	sent     chan sent
	answers  chan record.Submission
	// over makes every task one that ended and can be continued. started counts
	// the new tasks, and result answers their start.
	over    bool
	started atomic.Int32
	result  app.OperationResult
	folder  unsentfolder.Folder
}

func (d *desk) Attach(ctx context.Context, a app.Arguments, opened func(app.Opening), emit attach.Emit) app.Attached {
	opened(app.Opening{Unsent: d.folder.Window().Task(a.TaskID), Submit: func(_ context.Context, line input.Line) record.Submission {
		d.sent <- sent{a.TaskID, line}
		return <-d.answers
	}})
	question := taskinteraction.InteractionRequest{ID: "r", Sequence: 4, Questions: []taskinteraction.InteractionQuestion{{ID: "color", Text: "Color for " + a.TaskID[:4] + "?", FreeText: true}}}
	state := record.State{Activity: activity.State{Name: activity.WaitingForYou}, Accepts: []string{"watch", "reply", "steer"}, Questions: []taskinteraction.InteractionRequest{question}}
	err := errors.Join(emit(record.Record{State: &state}), emit(record.Record{Question: &record.Question{Sequence: 4, InteractionRequest: question}}))
	if d.over {
		err = errors.Join(err, emit(record.Record{End: &record.End{Activity: activity.State{Name: activity.Ended}, Verdict: "committed", Continuation: &currentview.CurrentContinuation{Resumable: true}}}))
	}
	if err != nil {
		return app.Attached{Exit: 1}
	}
	d.followed <- a.TaskID
	<-ctx.Done()
	d.left <- a.TaskID
	return app.Attached{Exit: 1}
}

func (d *desk) Continue(context.Context, app.Arguments) app.OperationResult {
	d.started.Add(1)
	return d.result
}

func taskPage(ids ...string) ui.Page {
	page := ui.Page{Columns: []ui.Column{{Title: "Task ID", Width: 16, Essential: true}, {Title: "Provider", Width: 17}, {Title: "State", Width: 15, Essential: true}, {Title: "Created", Width: 60}}}
	for _, id := range ids {
		entry := ui.Entry{ID: id, Conversation: id, Cells: []ui.Cell{{Text: id}, {Text: "codex"}, {Text: "waiting for you", Role: ui.RoleAttention}, {Text: "today"}}, Details: []ui.DetailGroup{{Title: "Identity", Fields: []ui.DetailField{{Label: "Task", Value: id}}}}}
		if id == elsewhere {
			entry.Conversation = ""
		}
		page.Entries = append(page.Entries, entry)
	}
	return page
}

func openDesk(t *testing.T) *desk {
	t.Helper()
	d := &desk{t: t, tracker: session.New(context.Background()), messages: make(chan tea.Msg, 256), followed: make(chan string, 16), left: make(chan string, 16), sent: make(chan sent, 4), answers: make(chan record.Submission)}
	d.model = newModel(Options{Sections: []ui.Section{{Name: "Tasks"}, {Name: "Teams"}}, Root: "/state", Conversations: d, Base: app.Arguments{Values: commandinput.Values{Root: "/state"}}}, d.tracker, func(message tea.Msg) { d.messages <- message })
	d.model.page = taskPage(taskA, taskB, elsewhere)
	t.Cleanup(func() {
		d.tracker.Stop()
		ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
		defer cancel()
		if err := d.tracker.JoinReads(ctx); err != nil {
			t.Error(err)
		}
	})
	d.model.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	return d
}

func awaited[T any](t *testing.T, from <-chan T) T {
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

func (d *desk) screen() string { return ansi.Strip(d.model.render()) }

// until gives the workbench what arrives until the screen shows every text.
func (d *desk) until(texts ...string) {
	d.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), hanglimit.Duration)
	defer cancel()
	for !d.shows(texts...) {
		select {
		case message := <-d.messages:
			d.model.Update(message)
		case <-ctx.Done():
			d.t.Fatalf("the screen does not show %q:\n%s", texts, d.screen())
		}
	}
}

func (d *desk) shows(texts ...string) bool {
	screen := d.screen()
	return !slices.ContainsFunc(texts, func(text string) bool { return !strings.Contains(screen, text) })
}

func (d *desk) press(names ...string) {
	keys := map[string]rune{"enter": tea.KeyEnter, "esc": tea.KeyEscape, "tab": tea.KeyTab, "up": tea.KeyUp, "down": tea.KeyDown}
	for _, name := range names {
		if code, named := keys[name]; named {
			d.model.Update(tea.KeyPressMsg{Code: code})
			continue
		}
		for _, letter := range name {
			d.model.Update(tea.KeyPressMsg{Code: letter, Text: string(letter)})
		}
	}
}

func (d *desk) follows(id string) {
	d.t.Helper()
	if got := awaited(d.t, d.followed); got != id {
		d.t.Fatalf("follows %s", got)
	}
	d.until("Conversation · "+id[:4], "Color for "+id[:4])
}

func TestTwoWaitingTasksAreAnsweredFromTheList(t *testing.T) {
	d := openDesk(t)
	d.press("enter")
	d.follows(taskA)
	d.press("enter", "teal")
	if !d.shows("teal", "Task ID", "State") || d.shows("Provider") {
		t.Fatalf("the list does not stay beside the conversation:\n%s", d.screen())
	}
	// Esc leaves the text, then the conversation. The draft stays.
	d.press("esc", "esc", "down")
	if left := awaited(t, d.left); left != taskA {
		t.Fatalf("still follows %s", taskA)
	}
	d.follows(taskB)
	d.press("enter", "enter", "navy", "enter")
	if got := awaited(t, d.sent); got.task != taskB || got.line.Message.Answers["color"][0] != "navy" || got.line.Message.Author != "tui" {
		t.Fatalf("%+v", got)
	}
	// Moving on does not stop the save.
	d.press("esc", "esc", "up")
	d.follows(taskA)
	d.answers <- record.Submission{Error: &record.Error{Code: "refused", Message: "too late"}}
	d.until("Error: Task "+taskB[:8], "1 results (o)")
	d.press("enter", "enter")
	d.until("teal")
	d.press("enter")
	if got := awaited(t, d.sent); got.task != taskA || got.line.Message.Answers["color"][0] != "teal" {
		t.Fatalf("%+v", got)
	}
	d.answers <- record.Submission{Delivery: &taskinteraction.InteractionDelivery{State: "queued"}}
	d.press("esc", "esc", "esc")
	if awaited(t, d.left) != taskB || awaited(t, d.left) != taskA || !d.shows("Provider") {
		t.Fatalf("the list did not get its width back:\n%s", d.screen())
	}
}

func TestARefreshDoesNotSwitchTheConversation(t *testing.T) {
	d := openDesk(t)
	d.press("enter")
	d.follows(taskA)
	d.press("esc")
	for _, ids := range [][]string{{taskB, taskA}, {taskB, elsewhere}} {
		d.model.loaded(loadedMsg{generation: d.model.generation, page: taskPage(ids...)})
		if d.model.pane.TaskID() != taskA || len(d.followed) != 0 {
			t.Fatalf("a refresh opened %s", d.model.pane.TaskID())
		}
	}
	// The list goes on refreshing beside the conversation.
	refreshed := taskPage(taskA)
	refreshed.Strip = "refreshed"
	d.model.sections[0].Load = func(context.Context, ui.PageRequest) (ui.Page, error) { return refreshed, nil }
	d.model.refreshTick()
	d.until("refreshed", "Conversation · "+taskA)
}

func TestARowWithoutAConversationShowsItsDetails(t *testing.T) {
	d := openDesk(t)
	d.press("down", "down", "enter")
	if !d.model.detail || len(d.followed) != 0 {
		t.Fatalf("a remote row does not open details:\n%s", d.screen())
	}
	d.press("esc", "up", "enter")
	d.follows(taskB)
	d.press("esc", "down")
	if awaited(t, d.left) != taskB || !d.shows("Task details", elsewhere) {
		t.Fatalf("a remote row beside the list shows:\n%s", d.screen())
	}
	d.press("up")
	d.follows(taskB)
	d.press("i")
	if !d.model.detail || !d.shows(taskB, "Identity") {
		t.Fatalf("i does not open details:\n%s", d.screen())
	}
}

func TestANarrowConversationTakesTheWholeWidth(t *testing.T) {
	d := openDesk(t)
	d.press("enter")
	d.follows(taskA)
	d.model.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.until("Color for aaaa?")
	if d.shows("Task ID") || !d.shows("Conversation · "+taskA, "Esc back to the list") {
		t.Fatalf("the narrow conversation shows:\n%s", d.screen())
	}
	for size, line := range map[tea.WindowSizeMsg]int{{Width: 38, Height: 12}: 12, {Width: 100, Height: 20}: 20, {Width: 80, Height: 24}: 24} {
		d.model.Update(size)
		lines := strings.Split(d.screen(), "\n")
		if len(lines) > line || slices.ContainsFunc(lines, func(row string) bool { return ansi.StringWidth(row) > size.Width }) {
			t.Fatalf("%dx%d does not fit:\n%s", size.Width, size.Height, d.screen())
		}
	}
	d.model.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	d.press("esc")
	if awaited(t, d.left) != taskA || !d.shows("Task ID") {
		t.Fatalf("the list did not return:\n%s", d.screen())
	}
	// A list that keeps the keys keeps the screen when the room goes.
	d.model.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	d.press("enter")
	d.follows(taskA)
	d.press("esc")
	d.model.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if awaited(t, d.left) != taskA || !d.shows("Task ID") {
		t.Fatalf("nobody can see what is followed:\n%s", d.screen())
	}
}

func TestAConversationObeysTheWorkbenchGuards(t *testing.T) {
	d := openDesk(t)
	d.press("enter")
	d.follows(taskA)
	d.model.sourceInvalid = true
	d.press("enter", "teal", "enter")
	d.until("Not sent: the state root changed")
	d.model.sourceInvalid, d.model.restartRequired = false, true
	d.press("enter")
	d.until("an earlier cleanup is not finished")
	if len(d.sent) != 0 {
		t.Fatal("a message was sent")
	}
	// Nobody writes or sends what cannot be seen.
	d.model.restartRequired = false
	d.model.Update(tea.WindowSizeMsg{Width: 30, Height: 8})
	d.press("hidden", "enter")
	d.model.Update(tea.PasteMsg{Content: "hidden"})
	d.model.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if len(d.sent) != 0 || d.shows("hidden") || !d.shows("teal") {
		t.Fatalf("hidden keys were taken:\n%s", d.screen())
	}
	// Text in the editor keeps q; outside it q quits, as in the list.
	d.press("q")
	if d.model.quitting {
		t.Fatal("q in a text quit")
	}
	d.press("esc", "q")
	if awaited(t, d.left) != taskA || !d.model.quitting {
		t.Fatal("q did not quit")
	}
}

func TestANewTaskStartsOnlyWhereTheWorkbenchMayStartOne(t *testing.T) {
	d := openDesk(t)
	d.over = true
	d.result = app.OperationResult{Response: controlresponse.Envelope{TaskRecord: "not_created"}, Err: errors.New("cleanup failed"), RestartRequired: true}
	d.model.checkContext = func(context.Context) error { return errors.New("another installation runs tasks here") }
	d.press("enter")
	d.follows(taskA)
	d.until("result verified")
	d.press("enter", "enter", "30m", "enter", "enter")
	d.until("Not started: another installation")
	if d.started.Load() != 0 {
		t.Fatal("a task was started")
	}
	d.model.checkContext = nil
	d.press("enter")
	d.until("Not started: cleanup failed")
	// The failed cleanup now blocks every other change from this workbench.
	if d.started.Load() != 1 || !d.model.restartRequired {
		t.Fatalf("%d starts, restart required: %t", d.started.Load(), d.model.restartRequired)
	}
}

// An update can take the right to start work from a workbench that stays open.
// Answering and stopping a task go on.
func TestAWorkbenchOfAnEarlierReleaseStartsNothing(t *testing.T) {
	d := openDesk(t)
	d.over = true
	refused := errors.New("another release runs tasks here")
	d.model.mayStart = func(request app.Arguments) error {
		if request.Command == "continue" {
			return refused
		}
		return nil
	}
	d.press("enter")
	d.follows(taskA)
	d.until("result verified")
	d.press("enter", "enter", "30m", "enter", "enter")
	d.until("Not started: another release")
	d.press("esc", "esc")
	ran := make(chan string, 2)
	for _, command := range []string{"continue", "cancel"} {
		d.model.runPrepared(ui.Action{ID: command, Kind: session.Effect, Run: func(context.Context, app.Arguments) ui.Feedback {
			ran <- command
			return ui.Feedback{Body: "done"}
		}}, uidefaults.Command(command))
	}
	d.until("2 results")
	if only := awaited(t, ran); only != "cancel" || len(ran) != 0 || d.started.Load() != 0 {
		t.Fatalf("%s ran, %d others, %d starts", only, len(ran), d.started.Load())
	}
}

func TestQuittingReportsASaveThatFailsLate(t *testing.T) {
	d := openDesk(t)
	d.press("enter")
	d.follows(taskA)
	d.press("enter", "teal", "enter")
	awaited(t, d.sent)
	d.press("esc", "q")
	d.answers <- record.Submission{Error: &record.Error{Code: "interaction_unavailable", Message: "too late"}}
	for len(d.tracker.Pending()) > 0 {
		d.model.Update(awaited(t, d.messages))
	}
	for len(d.messages) > 0 {
		d.model.Update(<-d.messages)
	}
	if completed := d.tracker.Snapshot().Completed; len(completed) != 1 || completed[0].Err == nil {
		t.Fatalf("the refused message is not reported: %+v", completed)
	}
}
