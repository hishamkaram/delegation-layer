package conversation

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/hishamkaram/delegation-layer/internal/attach/record"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
	"github.com/hishamkaram/delegation-layer/internal/tasklifecycle/observe/activity"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/answering"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/editor"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/outbox"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/succession"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation/internal/wrapping"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/style"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/taskstate"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

const (
	// minimumTranscript is what the writing area always leaves to read.
	minimumTranscript = 2
	leastNoticeRows   = 3
	storedNote        = "Kept by the task and the provider."
)

// arrange makes the screen fit what was changed. Everything that changes the
// pane ends with it.
func (p *Pane) arrange() {
	p.reconsider()
	p.fill()
	if p.task.transcript != nil {
		p.task.transcript.Resize(p.width, p.height-1-len(p.footer()))
	}
}

// View draws exactly the size that Resize set.
func (p *Pane) View() string {
	if p.task.transcript == nil || p.height == 0 {
		return ""
	}
	lines := append([]string{p.statusLine()}, strings.Split(p.task.transcript.View(), "\n")...)
	lines = append(lines, p.footer()...)
	if len(lines) > p.height {
		lines = lines[:p.height]
	}
	for index, line := range lines {
		lines[index] = ansi.Truncate(line, p.width, "")
	}
	return strings.Join(lines, "\n")
}

func (p *Pane) statusLine() string {
	text, role := p.status()
	if count := len(p.waiting()); count > 0 {
		text += fmt.Sprintf(" · %d to answer", count)
	}
	if !p.task.transcript.Following() {
		text += " · End: newest"
	}
	return style.Semantic(style.OneLine("● "+text, p.width), role)
}

func (p *Pane) status() (string, ui.DisplayRole) {
	entries := p.task.entries
	if end := entries.End(); end != nil {
		return ending(end)
	}
	if p.task.over {
		return "no longer followed", ui.RoleNegative
	}
	if entries.State() == nil {
		return "opening", ui.RoleNeutral
	}
	return describe(entries.State().Activity), taskstate.Role(entries.State().Activity.Name)
}

func describe(state activity.State) string {
	text := taskstate.Text(state.Name)
	if state.Reason != "" {
		text += ": " + taskstate.Reason(state.Reason)
	}
	return text
}

func ending(end *record.End) (string, ui.DisplayRole) {
	switch end.Verdict {
	case task.VerdictCommitted:
		return describe(end.Activity) + " · result verified", ui.RolePositive
	case "":
		return describe(end.Activity) + " · no result", ui.RoleWarning
	}
	return describe(end.Activity) + " · result rejected", ui.RoleNegative
}

// footer is the writing area with its notices and the keys that work now.
func (p *Pane) footer() []string {
	notices := p.noticeRows()
	hint := style.OneLine(p.hint(), p.width)
	if p.mode == reading {
		return append(notices, hint)
	}
	// The caption and the hint take one row each.
	room := max(1, min(p.height/2, p.height-1-minimumTranscript)-2-len(notices))
	lines := append([]string{p.caption()}, p.writing(room)...)
	return append(append(lines, notices...), hint)
}

// noticeRows is what stays true and, below it, the news. Neither hides the other: if
// there is no room for both, each is cut.
func (p *Pane) noticeRows() []string {
	text, role := p.standing()
	standing := wrapping.Rows(text, p.width)
	last := p.notices[p.task.id]
	news := wrapping.Rows(last.text, p.width)
	room := max(leastNoticeRows, p.height/2-2)
	standing = cut(standing, max(room-len(news), (room+1)/2), p.width)
	news = cut(news, room-len(standing), p.width)
	rows := make([]string, 0, len(standing)+len(news))
	for _, row := range standing {
		rows = append(rows, style.Semantic(row, role))
	}
	for _, row := range news {
		rows = append(rows, style.Semantic(row, last.role))
	}
	return rows
}

func cut(rows []string, limit, width int) []string {
	if len(rows) <= limit {
		return rows
	}
	rows = rows[:limit]
	rows[limit-1] = ansi.Truncate(rows[limit-1], max(0, width-1), "") + "…"
	return rows
}

// standing is what stays true until something settles it.
func (p *Pane) standing() (string, ui.DisplayRole) {
	if held := p.desk.Held(p.task.id); held != nil {
		if held.State == succession.Starting {
			return "Starting task " + held.TaskID + "…", ui.RoleNeutral
		}
		return fmt.Sprintf("The new task may or may not exist (%s). Look first: %s. Enter starts exactly the same one again. Ctrl+X gives it up, so that you can start another.", held.Problem, strings.Join(p.inspect("status", held.TaskID), " ")), ui.RoleWarning
	}
	if _, state, problem, found := p.outbox.Held(p.task.id); found {
		if state == outbox.Saving {
			return "Saving the message…", ui.RoleNeutral
		}
		keys := "Press Enter"
		if !p.repeatable() {
			keys = "Press Esc until nothing is being written and then Enter"
		}
		return "The last message may or may not be saved (" + problem + "). " + keys + " to send exactly the same message again.", ui.RoleWarning
	}
	if p.task.failure != "" {
		text := "Following stopped: " + p.task.failure
		if p.task.collect {
			text += ". Collect the task to save its result."
		}
		return text, ui.RoleNegative
	}
	return "", ui.RoleNeutral
}

func (p *Pane) caption() string {
	title := ""
	switch p.mode {
	case guiding:
		title = "Guidance as " + author.Display(p.options.Author)
	case replying:
		_, at := p.task.panel.Question()
		title = "Answer"
		if count := len(p.task.panel.Request().Questions); count > 1 {
			title = fmt.Sprintf("Answer %d of %d", at+1, count)
		}
		if p.task.panel.Closed() {
			title += " · the question is closed"
		}
	case briefing, budgeting, confirming:
		title = "Continue in a new task"
	case reading:
	}
	title = ansi.Truncate("─ "+title+" ", p.width, "…")
	return style.Accent(title) + strings.Repeat("─", max(0, p.width-ansi.StringWidth(title)))
}

func (p *Pane) hint() string {
	if p.unfocused {
		return "Enter goes to this conversation"
	}
	if again := p.againHint(); again != "" {
		return again
	}
	switch p.mode {
	case guiding:
		switch {
		case p.resumable():
			return "Tab continue in a new task · Esc back"
		case !p.guidable():
			return "Tab next · Esc back"
		}
		return "Enter send · Ctrl+J new line · Tab next · Esc back"
	case replying:
		return p.replyHint()
	case briefing:
		return "Enter next · Ctrl+J new line · Esc back"
	case budgeting:
		return "Enter next · Esc back"
	case confirming:
		return "Enter start the new task · Esc back"
	case reading:
	}
	does := ""
	if targets := p.targets(); len(targets) > 0 && targets[0].over {
		does = "Enter unsent answer · "
	} else if len(targets) > 0 {
		does = map[mode]string{replying: "Enter answer · ", guiding: "Enter write · ", briefing: "Enter continue · "}[targets[0].mode]
	}
	return does + "↑↓ scroll · Esc leave"
}

// againHint says what settles an unclear start or message, if there is one that
// the keys reach from here.
func (p *Pane) againHint() string {
	switch {
	case p.startable() && p.mode == reading:
		return "Enter start the same again · Ctrl+X give it up · ↑↓ scroll · Esc leave"
	case p.startable() && p.continuing():
		return "Enter start the same again · Ctrl+X give it up · Esc back"
	case p.repeatable() && p.mode == reading:
		return "Enter send the same again · Tab write · ↑↓ scroll · Esc leave"
	case p.repeatable():
		return "Enter send the same again · Esc back"
	}
	return ""
}

func (p *Pane) replyHint() string {
	panel := p.task.panel
	question, at := panel.Question()
	row, _ := panel.Selected()
	var keys []string
	switch {
	case panel.Closed():
		return "Esc drop the answer"
	case panel.Confirming():
		return "Enter once more to confirm · Esc no"
	case row.Kind == answering.Choice && question.Multiple:
		keys = append(keys, "Space pick")
	}
	if at < len(panel.Request().Questions)-1 {
		keys = append(keys, "Enter next")
	} else {
		keys = append(keys, "Enter send")
	}
	keys = append(keys, "↑↓ move")
	if at > 0 {
		keys = append(keys, "Ctrl+B previous")
	}
	if row.Kind == answering.Text {
		keys = append(keys, "Ctrl+J new line")
	}
	return strings.Join(append(keys, "Tab next", "Esc back"), " · ")
}

// writing draws what the person is writing in at most room rows.
func (p *Pane) writing(room int) []string {
	switch p.mode {
	case guiding:
		return p.edit(room, "What the task should know", storedNote)
	case replying:
		return p.question(room)
	case briefing:
		return p.edit(room, "What to do next", "Empty: the same brief again.")
	case budgeting:
		return p.edit(room, "How long it may run", "Time limit: 30m, 2h or unlimited.")
	case confirming:
		rows := wrapping.Rows(fmt.Sprintf("Start a new task that continues %s in the same session, with the same permissions and a time limit of %s?", p.task.id, p.budget()), p.width)
		return rows[:min(room, len(rows))]
	case reading:
	}
	return nil
}

// edit draws the text. While it is empty, it shows what to write and a note about
// it. A single row that is too narrow for both shows the note, which fits the
// smallest screen; the caption above says what is written.
func (p *Pane) edit(room int, prompt, note string) []string {
	if room == 1 {
		both := prompt + ". " + note
		if ansi.StringWidth(editor.Marker+both) > p.width {
			both = note
		}
		prompt = both
	}
	p.editor.Prompt(prompt)
	p.editor.Resize(p.width, room)
	rows := strings.Split(p.editor.View(), "\n")
	if p.editor.Text() == "" && len(rows) < room {
		rows = append(rows, style.Semantic(style.OneLine(note, p.width), ui.RoleNeutral))
	}
	return rows
}

// question draws the current part of a question and keeps the selected row in
// view. The transcript above has the whole question too.
func (p *Pane) question(room int) []string {
	panel := p.task.panel
	question, at := panel.Question()
	answer := p.answers()[at]
	lines := wrapping.Rows(strings.TrimSpace(question.Text+"\n"+panel.Instruction()), p.width)
	_, selected := panel.Selected()
	from, to := 0, 0
	for index, row := range panel.Rows() {
		drawn := p.row(row, slices.Contains(answer.Picked, row.Choice), answer.Text, index == selected, room)
		if index == selected {
			from, to = len(lines), len(lines)+len(drawn)
		}
		lines = append(lines, drawn...)
	}
	start := min(from, max(0, to-room))
	return lines[start:min(len(lines), start+room)]
}

func (p *Pane) row(row answering.Row, picked bool, text string, selected bool, room int) []string {
	marker := "  "
	if selected {
		marker = "> "
	}
	label := row.Label
	switch row.Kind {
	case answering.Choice:
		mark := "( ) "
		if picked {
			mark = "(x) "
		}
		label = fmt.Sprintf("%s%d. %s", mark, row.Choice+1, label)
	case answering.Text:
		if selected && !p.task.panel.Closed() {
			return p.edit(max(1, room-1), "Your own answer", storedNote)
		}
		label = "Write your own answer"
		if first, _, _ := strings.Cut(strings.TrimSpace(text), "\n"); first != "" {
			label = "Your own answer: " + ansi.Truncate(first, p.width, "")
		}
		return []string{style.SelectionStyle(marker+style.OneLine(label, max(1, p.width-len(marker))), selected)}
	case answering.Skip, answering.Decline, answering.Cancel:
		if selected && p.task.panel.Confirming() {
			label += "?"
		}
	}
	rows := wrapping.Rows(label, max(1, p.width-len(marker)))
	for index, line := range rows {
		if index > 0 {
			marker = "  "
		}
		rows[index] = style.SelectionStyle(marker+line, selected)
	}
	return rows
}
