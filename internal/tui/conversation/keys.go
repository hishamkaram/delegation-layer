package conversation

import (
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/attach/conversation/compose"
	"github.com/hishamkaram/delegation-layer/internal/config"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/unsent"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/resumption"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/answering"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/outbox"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/transcript"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

// target is one thing that a person can write now.
type target struct {
	mode    mode
	request taskinteraction.InteractionRequest
	// over means that the question takes no answer any more.
	over bool
}

func (p *Pane) targets() []target {
	var targets []target
	for _, open := range p.waiting() {
		targets = append(targets, target{mode: replying, request: open})
	}
	if p.guidable() || p.leftGuidance() {
		targets = append(targets, target{mode: guiding})
	}
	if p.resumable() {
		targets = append(targets, target{mode: briefing})
	}
	return append(targets, p.leftAnswers()...)
}

// leftGuidance reports guidance that the task did not live to receive and that
// is not the brief of the next one. The person can still look at it and drop it.
func (p *Pane) leftGuidance() bool {
	place := unsent.Place{Use: unsent.Guidance}
	written := p.written(p.task.id)
	return written.At(place) != nil && (!p.resumable() || written.NextBrief() != place)
}

func (p *Pane) guidable() bool {
	entries := p.task.entries
	return entries.State() != nil && !entries.Closed() && entries.Refuses("steer") == ""
}

// leftAnswers lists the questions that have an unsent answer but take none any
// more. The person can still look at it and drop it.
func (p *Pane) leftAnswers() []target {
	entries := p.task.entries
	if entries.State() == nil && entries.End() == nil {
		return nil
	}
	waiting := p.waiting()
	var over []target
	for _, sequence := range p.drafts.Questions(p.task.id) {
		if slices.ContainsFunc(waiting, func(open taskinteraction.InteractionRequest) bool { return open.Sequence == sequence }) {
			continue
		}
		request, found := entries.Asked(sequence)
		if !found {
			request = forgotten(sequence, p.drafts.Parts(p.task.id, sequence))
		}
		over = append(over, target{mode: replying, request: request, over: true})
	}
	return over
}

// forgotten stands in for a question that is too old to be held here.
func forgotten(sequence uint64, parts int) taskinteraction.InteractionRequest {
	request := taskinteraction.InteractionRequest{Sequence: sequence, Questions: make([]taskinteraction.InteractionQuestion, parts)}
	for part := range request.Questions {
		request.Questions[part] = taskinteraction.InteractionQuestion{Text: "This question is too old to be shown here.", FreeText: true}
	}
	return request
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
func (p *Pane) Key(key tea.KeyPressMsg) (leave bool) {
	if p.task.entries == nil {
		return true
	}
	defer func() {
		p.keepUp(p.task.id)
		p.arrange()
	}()
	name := key.String()
	if move, scrolls := pageMoves[name]; scrolls {
		p.task.transcript.Scroll(move)
		return false
	}
	if p.mode == reading {
		return p.readingKey(name)
	}
	switch {
	case name == "esc":
		p.back()
	case name == "tab":
		p.next()
	case name == "enter":
		p.accept()
	case name == "ctrl+x" && p.continuing() && p.startable():
		p.giveUp()
	case p.mode == replying && p.panelKey(name):
	case p.typing() && !p.locked():
		p.write(func(room int) error { return p.editor.Press(key, room) })
	}
	return false
}

var (
	pageMoves = map[string]transcript.Move{"pgup": transcript.PageUp, "pgdown": transcript.PageDown}
	lineMoves = map[string]transcript.Move{
		"up": transcript.Up, "k": transcript.Up, "down": transcript.Down, "j": transcript.Down,
		"home": transcript.Top, "g": transcript.Top, "end": transcript.Bottom, "G": transcript.Bottom,
	}
)

func (p *Pane) readingKey(name string) (leave bool) {
	if move, scrolls := lineMoves[name]; scrolls {
		p.task.transcript.Scroll(move)
		return false
	}
	switch {
	case name == "q" || name == "esc":
		return true
	case p.startable() && name == "enter":
		p.beginAgain()
	case p.startable() && name == "ctrl+x":
		p.giveUp()
	case name == "enter" && p.repeatable():
		p.repeat()
	case name == "enter" || name == "tab":
		p.next()
	}
	return false
}

// next goes to the first thing to write, then to the one after it, and after
// the last back to reading.
func (p *Pane) next() {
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
		p.enter(targets[at])
		return
	}
	if p.mode == reading {
		p.tell(p.whyNothing(), ui.RoleNeutral)
	}
	p.mode = reading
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

func (p *Pane) enter(to target) {
	delete(p.notices, p.task.id)
	p.mode = to.mode
	switch to.mode {
	case replying:
		if p.task.panel == nil || p.task.panel.Request().Sequence != to.request.Sequence {
			p.task.panel = answering.New(to.request)
		}
		if to.over {
			p.task.panel.Close()
		}
	case reading, guiding, briefing, budgeting, confirming:
	}
}

// fill brings the editor in line with the place where the person is. It comes
// after everything that can change either, so nobody writes over a text unseen.
func (p *Pane) fill() {
	if !p.typing() {
		p.editor.Blur()
		return
	}
	if text := p.shownAt(p.place()).Text; text != p.filled {
		p.editor.SetText(text)
		p.filled = text
	}
	p.editor.Focus()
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
				p.drafts.Drop(p.task.id, unsent.Letter{Question: p.task.panel.Request().Sequence}.From)
			}
			p.leavePanel()
			return
		}
	}
	p.mode = reading
}

func (p *Pane) leavePanel() {
	p.task.panel = nil
	if p.mode == replying {
		p.mode = reading
	}
}

// panelKey handles the keys that move between the rows and parts of a question.
func (p *Pane) panelKey(name string) (done bool) {
	if p.locked() {
		return false
	}
	panel, by := p.task.panel, p.rowStep(name)
	switch {
	case name == "ctrl+b":
		panel.Back()
	case by != 0:
		panel.Step(by)
		delete(p.notices, p.task.id)
	case p.typing():
		return false
	case name == "space":
		p.drafts.Put(p.place(), panel.Toggle(p.drafts.At(p.place())))
	default:
		selectChoice(panel, name)
	}
	return true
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
func (p *Pane) accept() {
	if p.locked() {
		switch {
		case p.continuing() && p.startable():
			p.beginAgain()
		case p.repeatable():
			p.repeat()
		}
		return
	}
	delete(p.notices, p.task.id)
	switch p.mode {
	case guiding:
		p.guide()
	case replying:
		p.reply()
	case briefing:
		p.accepted, p.mode = p.brief(), budgeting
	case budgeting:
		if _, err := config.ParseExecutionBudget(p.budget()); err != nil {
			p.tell("The new task needs a time limit such as 30m or 2h, or the word unlimited.", ui.RoleNegative)
			return
		}
		p.mode = confirming
	case confirming:
		p.begin()
	case reading:
	}
}

// continuing reports that the person writes for a new task.
func (p *Pane) continuing() bool {
	return p.mode == briefing || p.mode == budgeting || p.mode == confirming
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
		p.save(letter, true)
	}
}

func (p *Pane) guide() {
	text := p.editor.Text()
	written := strings.TrimSpace(text) != ""
	switch taken := p.guidable(); {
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

func (p *Pane) reply() {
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
}

// Paste adds text where the person writes. It never sends any.
func (p *Pane) Paste(text string) {
	switch {
	case p.task.entries == nil:
	case !p.typing():
		p.tell("Nothing takes text here. Press Enter first.", ui.RoleNeutral)
		p.arrange()
	case !p.locked():
		p.write(func(room int) error { return p.editor.Paste(text, room) })
		p.keepUp(p.task.id)
		p.arrange()
	}
}

// write edits the text and keeps it as the draft of this place.
func (p *Pane) write(edit func(room int) error) {
	place, before := p.place(), p.editor.Text()
	if err := edit(p.drafts.Room(place)); err != nil {
		p.tell(err.Error(), ui.RoleNegative)
		return
	}
	text := p.editor.Text()
	if text == before {
		return
	}
	p.filled = text
	delete(p.notices, p.task.id)
	written := compose.Answer{Text: text}
	if p.mode == replying {
		question, _ := p.task.panel.Question()
		written = p.drafts.At(place).Type(question, text)
	}
	p.drafts.Put(place, written)
}
