// Package conversation shows one task at a time as a conversation and lets a
// person answer and guide it. The terminal workbench and the attach command
// show the same pane. Every message and every new task goes through its
// existing owner; the pane only keeps what a person has not sent yet.
package conversation

import (
	"context"
	"slices"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/attach"
	"github.com/hishamkaram/delegation-layer/internal/attach/conversation"
	"github.com/hishamkaram/delegation-layer/internal/attach/conversation/compose"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/answering"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/draft"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/editor"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/following"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/outbox"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/succession"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/transcript"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uidefaults "github.com/hishamkaram/delegation-layer/internal/tui/ui/defaults"
)

// Backend is the part of the application that a conversation uses.
type Backend interface {
	Attach(context.Context, app.Arguments, func(attach.Submit), attach.Emit) app.Attached
	Continue(context.Context, app.Arguments) app.OperationResult
}

type Options struct {
	Backend Backend
	Tracker *session.Tracker
	Publish func(tea.Msg)
	// Base names the absolute state root and the tools that a new task inherits.
	Base app.Arguments
	// Author labels the messages of this screen.
	Author string
	// MayWrite says why this screen must not change anything in the root any
	// more. It may be nil.
	MayWrite func() error
	// MayContinue says why this process must not start a new task in the root. It
	// may read files, so it runs beside the screen. It may be nil.
	MayContinue func(ctx context.Context, taskID string) error
	// Elsewhere receives what went wrong for a task that is not on the screen. It
	// may be nil.
	Elsewhere func(text string)
}

type mode uint8

const (
	reading mode = iota
	replying
	guiding
	briefing
	budgeting
	confirming
)

type notice struct {
	text string
	role ui.DisplayRole
}

// shown is the one task on the screen. Another watch replaces all of it.
type shown struct {
	id         string
	stop       context.CancelFunc
	submit     attach.Submit
	entries    *conversation.Conversation
	transcript *transcript.Transcript
	// over means that no more records come. failure says why if the task had not
	// ended.
	over    bool
	exit    int
	failure string
	// collect means that the task ended but its result has to be saved first.
	collect bool
	// answered lists the questions whose reply was saved here before the task's
	// records show it.
	answered map[uint64]bool
	panel    *answering.Panel
}

type Pane struct {
	options       Options
	width, height int
	watch         uint64
	task          shown
	mode          mode
	editor        *editor.Editor
	drafts        *draft.Store
	outbox        *outbox.Box
	desk          *succession.Desk
	notices       map[string]notice
	// open lists the finished operations whose outcome is still unclear, by the
	// message or the new task they are about.
	open            map[string][]uint64
	last            Outcome
	restartRequired bool
	closing         bool
	// unfocused means that the keys go to another part of the screen.
	unfocused bool
}

// Outcome is what the pane knows about its task when the person leaves it.
type Outcome struct {
	TaskID string
	// Shown means that the task could be read at all.
	Shown bool
	// Ended means that the task itself ended. Resumable means that a new task can
	// continue it.
	Ended, Resumable bool
	// Collect means that `delegate collect` has to save the result first.
	Collect bool
	// Exit and Failure say how the watch ended by itself, as attach --json does.
	Exit    int
	Failure string
}

func New(options Options) *Pane {
	return &Pane{
		options: options, editor: editor.New(), drafts: draft.New(), outbox: outbox.New(), desk: succession.New(),
		notices: map[string]notice{}, open: map[string][]uint64{},
	}
}

// Open shows a task and follows it. A task that is already followed, or was
// until its end, stays as it is.
func (p *Pane) Open(id string) {
	if p.task.id == id && (!p.task.over || p.task.entries.End() != nil) {
		return
	}
	p.Close()
	p.task = shown{id: id, entries: conversation.New(), transcript: transcript.New(), answered: map[uint64]bool{}}
	a := uidefaults.Command("attach")
	a.Root, a.TaskID, a.AttachAll = p.options.Base.Root, id, p.options.Base.AttachAll
	stop, err := following.Start(p.options.Tracker, p.options.Publish, p.watch, func(ctx context.Context, opened func(attach.Submit), emit attach.Emit) app.Attached {
		return p.options.Backend.Attach(ctx, a, opened, emit)
	})
	if err != nil {
		p.task.over, p.task.failure = true, err.Error()
	}
	p.task.stop = stop
	p.arrange()
}

// Close stops following. It touches neither the task nor a save that runs.
// Unsent text is kept for the next time.
func (p *Pane) Close() {
	if p.task.stop != nil {
		p.task.stop()
	}
	p.watch++
	p.task, p.mode = shown{}, reading
	p.editor.Blur()
}

// Shutdown ends the pane with its screen. What finishes later is reported by the
// screen's own end.
func (p *Pane) Shutdown() {
	if p.closing {
		return
	}
	p.last, p.closing = p.seen(), true
	p.Close()
}

// TaskID names the task on the screen, if there is one.
func (p *Pane) TaskID() string { return p.task.id }

// Outcome describes the task on the screen, or the last one after Shutdown. A
// task is not offered while its new task may exist.
func (p *Pane) Outcome() Outcome {
	outcome := p.last
	if !p.closing {
		outcome = p.seen()
	}
	if _, _, _, continued := p.desk.Held(outcome.TaskID); continued {
		outcome.Resumable = false
	}
	return outcome
}

// seen is what the records say about the task on the screen.
func (p *Pane) seen() Outcome {
	if p.task.entries == nil {
		return Outcome{}
	}
	return Outcome{
		TaskID: p.task.id, Shown: p.task.entries.State() != nil, Ended: p.task.entries.End() != nil, Resumable: p.resumable(),
		Collect: p.task.collect, Exit: p.task.exit, Failure: p.task.failure,
	}
}

// RestartRequired reports that a new task's start kept custody of a failed cleanup.
func (p *Pane) RestartRequired() bool { return p.restartRequired }

// Focus says whether the keys come here. Text that is not sent stays.
func (p *Pane) Focus(focused bool) {
	p.unfocused = !focused
	if !focused {
		p.mode = reading
		p.editor.Blur()
	}
	p.arrange()
}

func (p *Pane) Resize(width, height int) {
	p.width, p.height = max(1, width), max(0, height)
	p.arrange()
}

// Update takes the pane's own messages, also those of an earlier watch. It
// reports false for any other.
func (p *Pane) Update(message tea.Msg) (cmd tea.Cmd, own bool) {
	switch msg := message.(type) {
	case following.Opened:
		if msg.Watch == p.watch {
			p.task.submit = msg.Submit
		}
	case following.Batch:
		if msg.Watch == p.watch {
			p.read(msg.Records)
		}
	case following.Ended:
		if msg.Watch == p.watch {
			p.ended(msg)
		}
	case saved:
		p.saved(msg)
	case started:
		p.started(msg)
	default:
		return nil, false
	}
	p.arrange()
	return nil, true
}

func (p *Pane) read(records []record.Record) {
	for _, sent := range records {
		p.task.entries.Apply(sent)
		if sent.Message != nil {
			if letter, settled := p.outbox.Seen(p.task.id, sent.Message.ID); settled {
				p.sent(letter)
			}
		}
	}
	p.task.transcript.Show(p.task.entries.Entries(), p.task.entries.Trimmed())
	p.followQuestions()
}

// followQuestions closes the panel of a question that takes no answer any more.
func (p *Pane) followQuestions() {
	panel := p.task.panel
	if panel == nil || panel.Closed() {
		return
	}
	sequence := panel.Request().Sequence
	if !slices.ContainsFunc(p.waiting(), func(open taskinteraction.InteractionRequest) bool { return open.Sequence == sequence }) {
		panel.Close()
	}
}

func (p *Pane) ended(msg following.Ended) {
	p.task.over, p.task.exit = true, msg.Result.Exit
	switch {
	case msg.Err != nil:
		p.task.failure, p.task.exit = msg.Err.Error(), 1
	case msg.Result.Failure != nil:
		p.task.failure, p.task.collect = msg.Result.Failure.Message, msg.Result.Failure.Code == record.CollectRequired
	}
}

// waiting lists the questions that a person can still answer.
func (p *Pane) waiting() []taskinteraction.InteractionRequest {
	return slices.DeleteFunc(p.task.entries.Waiting(), func(open taskinteraction.InteractionRequest) bool { return p.task.answered[open.Sequence] })
}

// place names the draft that the editor holds now.
func (p *Pane) place() draft.Place {
	place := draft.Place{Task: p.task.id}
	switch p.mode {
	case replying:
		_, part := p.task.panel.Question()
		place.Use, place.Question, place.Part = draft.Answer, p.task.panel.Request().Sequence, part
	case briefing:
		place.Use = draft.Brief
	case budgeting:
		place.Use = draft.Budget
	case reading, guiding, confirming:
	}
	return place
}

// answers lists the drafts of every part of the open question.
func (p *Pane) answers() []compose.Answer {
	place := p.place()
	answers := make([]compose.Answer, len(p.task.panel.Request().Questions))
	for part := range answers {
		place.Part = part
		answers[part] = p.drafts.At(place)
	}
	return answers
}

// elsewhere reports a failure that the person cannot see here now.
func (p *Pane) elsewhere(task, text string) {
	if task != p.task.id && !p.closing && p.options.Elsewhere != nil {
		p.options.Elsewhere("Task " + task + ": " + text)
	}
}

func (p *Pane) tell(text string, role ui.DisplayRole) {
	p.notices[p.task.id] = notice{text: text, role: role}
}
