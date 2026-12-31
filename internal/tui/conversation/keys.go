package conversation

import (
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/attach/conversation/compose"
	"github.com/hishamkaram/delegation-layer/internal/config"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/resumption"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/answering"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/draft"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/outbox"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/transcript"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

// target is one thing that a person can write now.
type target struct {
	mode    mode
	request taskinteraction.InteractionRequest
}

func (p *Pane) targets() []target {
	var targets []target
	for _, open := range p.waiting() {
		targets = append(targets, target{mode: replying, request: open})
	}
	entries := p.task.entries
	if entries.State() != nil && !entries.Closed() && entries.Refuses("steer") == "" {
		targets = append(targets, target{mode: guiding})
	}
	if p.resumable() {
		targets = append(targets, target{mode: briefing})
	}
	return targets
}

// resumable also counts a task whose runner has not let go yet. Nobody tells the
// screen when it does, and the start waits for it or refuses.
func (p *Pane) resumable() bool {
	end := p.task.entries.End()
	if end == nil || end.Continuation == nil {
		return false
	}
	return end.Continuation.Resumable || end.Continuation.Reason == resumption.RunnerActive
}

// Key handles one key. It reports leave when the person is done with the pane.
func (p *Pane) Key(key tea.KeyPressMsg) (cmd tea.Cmd, leave bool) {
	if p.task.entries == nil {
		return nil, true
	}
	defer p.arrange()
	name := key.String()
	if move, scrolls := pageMoves[name]; scrolls {
		p.task.transcript.Scroll(move)
		return nil, false
	}
	if p.mode == reading {
		return p.readingKey(name)
	}
	switch name {
	case "esc":
		p.back()
		return nil, false
	case "tab":
		return p.next(), false
	case "enter":
		return p.accept(), false
	}
	if p.mode == replying {
		if cmd, done := p.panelKey(name); done {
			return cmd, false
		}
	}
	return p.Input(key), false
}

var (
	pageMoves = map[string]transcript.Move{"pgup": transcript.PageUp, "pgdown": transcript.PageDown}
	lineMoves = map[string]transcript.Move{
		"up": transcript.Up, "k": transcript.Up, "down": transcript.Down, "j": transcript.Down,
		"home": transcript.Top, "g": transcript.Top, "end": transcript.Bottom, "G": transcript.Bottom,
	}
)

func (p *Pane) readingKey(name string) (cmd tea.Cmd, leave bool) {
	if move, scrolls := lineMoves[name]; scrolls {
		p.task.transcript.Scroll(move)
		return nil, false
	}
	switch name {
	case "q", "esc":
		return nil, true
	case "enter":
		if p.repeatable() {
			p.repeat()
			return nil, false
		}
		return p.next(), false
	case "tab":
		return p.next(), false
	}
	return nil, false
}

// next goes to the first thing to write, then to the one after it, and after
// the last back to reading.
func (p *Pane) next() tea.Cmd {
	targets, at := p.targets(), 0
	if p.mode != reading {
		at = 1 + slices.IndexFunc(targets, func(one target) bool {
			switch p.mode {
			case replying:
				return one.mode == replying && one.request.Sequence == p.task.panel.Request().Sequence
			case briefing, budgeting, confirming:
				return one.mode == briefing
			case reading, guiding:
			}
			return one.mode == p.mode
		})
	}
	if at < len(targets) {
		return p.enter(targets[at])
	}
	if p.mode == reading {
		p.tell(p.whyNothing(), ui.RoleNeutral)
	}
	p.mode = reading
	p.editor.Blur()
	return nil
}

func (p *Pane) whyNothing() string {
	entries := p.task.entries
	switch end := entries.End(); {
	case p.resumable():
		return "The task has ended. Press Tab to continue it in a new task."
	case end != nil && end.Continuation != nil && end.Continuation.Reason != "":
		return "The task has ended and cannot be continued: " + end.Continuation.Reason + "."
	case end != nil:
		return "The task has ended and cannot be continued."
	case entries.State() == nil:
		return "The task is still being opened."
	case entries.Closed():
		return "The task takes no more messages."
	}
	reason := entries.Refuses("steer")
	return "Nothing can be sent now: " + reason.Describe() + "."
}

func (p *Pane) enter(to target) tea.Cmd {
	delete(p.notices, p.task.id)
	p.mode = to.mode
	switch to.mode {
	case replying:
		if p.task.panel == nil || p.task.panel.Request().Sequence != to.request.Sequence {
			p.task.panel = answering.New(to.request)
		}
	case briefing:
		// Guidance that the task did not live to receive starts the new brief.
		guidance, brief := draft.Place{Task: p.task.id}, draft.Place{Task: p.task.id, Use: draft.Brief}
		if _, _, _, held := p.outbox.Held(p.task.id); !held && p.drafts.At(brief).Empty() {
			unsent := p.drafts.At(guidance)
			p.drafts.Put(guidance, compose.Answer{})
			p.drafts.Put(brief, unsent)
		}
	case reading, guiding, budgeting, confirming:
	}
	return p.load()
}

// load shows the draft of the current place in the editor.
func (p *Pane) load() tea.Cmd {
	p.editor.SetText(p.drafts.At(p.place()).Text)
	return p.focus()
}

func (p *Pane) focus() tea.Cmd {
	if p.typing() {
		return p.editor.Focus()
	}
	p.editor.Blur()
	return nil
}

// typing reports that keys go into the editor.
func (p *Pane) typing() bool {
	switch p.mode {
	case guiding, briefing, budgeting:
		return true
	case replying:
		row, _ := p.task.panel.Selected()
		return row.Kind == answering.Text
	case reading, confirming:
	}
	return false
}

// back leaves the smallest thing first. A draft stays, except the one for a
// question that is over, unless its save is not settled.
func (p *Pane) back() {
	delete(p.notices, p.task.id)
	if p.mode == replying {
		if p.task.panel.Confirming() {
			p.task.panel.Step(0)
			return
		}
		if p.task.panel.Closed() {
			if !p.locked() {
				p.drafts.ClearAnswer(p.task.id, p.task.panel.Request().Sequence)
			}
			p.leavePanel()
			return
		}
	}
	p.mode = reading
	p.editor.Blur()
}

func (p *Pane) leavePanel() {
	p.task.panel = nil
	if p.mode == replying {
		p.mode = reading
		p.editor.Blur()
	}
}

// panelKey handles the keys that move between the rows and parts of a question.
func (p *Pane) panelKey(name string) (cmd tea.Cmd, done bool) {
	if p.locked() {
		return nil, false
	}
	panel, by := p.task.panel, p.rowStep(name)
	switch {
	case name == "ctrl+b":
		panel.Back()
		return p.load(), true
	case by != 0:
		panel.Step(by)
		delete(p.notices, p.task.id)
	case p.typing():
		return nil, false
	case name == "space":
		p.drafts.Put(p.place(), panel.Toggle(p.drafts.At(p.place())))
		return p.load(), true
	default:
		selectChoice(panel, name)
	}
	return p.focus(), true
}

// rowStep keeps up and down inside a text until its first or last row.
func (p *Pane) rowStep(name string) int {
	switch {
	case name == "up" && (!p.typing() || p.editor.AtTop()):
		return -1
	case name == "down" && (!p.typing() || p.editor.AtBottom()):
		return 1
	}
	return 0
}

// selectChoice goes to a choice by its number.
func selectChoice(panel *answering.Panel, name string) {
	number, err := strconv.Atoi(name)
	if rows := panel.Rows(); err == nil && number >= 1 && number <= len(rows) && rows[number-1].Kind == answering.Choice {
		panel.Select(number - 1)
	}
}

// accept is what Enter does while something is written.
func (p *Pane) accept() tea.Cmd {
	if p.locked() {
		if p.repeatable() {
			p.repeat()
		}
		return nil
	}
	delete(p.notices, p.task.id)
	switch p.mode {
	case guiding:
		p.guide()
	case replying:
		return p.reply()
	case briefing:
		p.mode = budgeting
		return p.load()
	case budgeting:
		if _, err := config.ParseExecutionBudget(p.budget()); err != nil {
			p.tell("The new task needs a time limit such as 30m or 2h, or the word unlimited.", ui.RoleNegative)
			return nil
		}
		p.mode = confirming
		return p.focus()
	case confirming:
		p.begin()
	case reading:
	}
	return nil
}

// repeatable reports that Enter saves an unclear message again. While reading
// this always works, because the question or the task it was for may be over.
func (p *Pane) repeatable() bool {
	state, _, here := p.held()
	return state == outbox.Unclear && (here || p.mode == reading)
}

// repeat saves an unclear message again exactly as it was. The task keeps one
// message for each ID.
func (p *Pane) repeat() {
	if !p.maySend() {
		return
	}
	if letter, again := p.outbox.Repeat(p.task.id); again {
		p.save(letter)
	}
}

func (p *Pane) guide() {
	text := p.editor.Text()
	written := strings.TrimSpace(text) != ""
	switch taken := slices.ContainsFunc(p.targets(), func(one target) bool { return one.mode == guiding }); {
	case !taken && written:
		p.tell("Not sent. "+p.whyNothing(), ui.RoleNegative)
		return
	case !taken:
		p.tell(p.whyNothing(), ui.RoleNeutral)
		return
	case !written:
		p.tell("Nothing is written yet.", ui.RoleNeutral)
		return
	}
	p.send(compose.Guide(text), 0)
}

func (p *Pane) reply() tea.Cmd {
	answers := p.answers()
	place := p.place()
	message, err := p.task.panel.Accept(answers)
	for part, answer := range answers {
		place.Part = part
		p.drafts.Put(place, answer)
	}
	if err != nil {
		p.tell(err.Error(), ui.RoleNegative)
	}
	if message != nil {
		p.send(*message, p.task.panel.Request().Sequence)
	}
	return p.load()
}

// Input gives the editor what is typed, pasted or due to blink.
func (p *Pane) Input(message tea.Msg) tea.Cmd {
	if p.task.entries == nil {
		return nil
	}
	_, pasted := message.(tea.PasteMsg)
	_, pressed := message.(tea.KeyPressMsg)
	if !p.typing() {
		if pasted {
			p.tell("Nothing takes text here. Press Enter first.", ui.RoleNeutral)
			p.arrange()
		}
		return nil
	}
	if p.locked() && (pasted || pressed) {
		return nil
	}
	defer p.arrange()
	place, before := p.place(), p.editor.Text()
	cmd, err := p.editor.Update(message, p.drafts.Room(place))
	if err != nil {
		p.tell(err.Error(), ui.RoleNegative)
		return nil
	}
	text := p.editor.Text()
	if text == before {
		return cmd
	}
	delete(p.notices, p.task.id)
	written := compose.Answer{Text: text}
	if p.mode == replying {
		question, _ := p.task.panel.Question()
		written = p.drafts.At(place).Type(question, text)
	}
	p.drafts.Put(place, written)
	return cmd
}
