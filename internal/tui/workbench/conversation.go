package workbench

import (
	"context"
	"errors"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/details"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/table"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uidefaults "github.com/hishamkaram/delegation-layer/internal/tui/ui/defaults"
)

// openEntry opens the conversation of a row, or the details of one that has
// none. Open details keep the row that they were opened for.
func (m *model) openEntry() {
	entry, ok := m.selectedEntry()
	if m.detailEntry != nil {
		entry, ok = *m.detailEntry, true
	}
	if !ok || entry.Conversation == "" {
		m.openDetail()
		return
	}
	m.navigationEpoch++
	m.closeDetail()
	m.beside.Enter(entry.Conversation)
}

// goBack closes the details that cover the list, or else what is beside it.
func (m *model) goBack() {
	m.navigationEpoch++
	if !m.detail {
		m.beside.Hide()
	}
	m.closeDetail()
}

// moveCursor is the person's own move, so what is beside the list follows.
func (m *model) moveCursor(to int) {
	m.navigationEpoch++
	m.cursor = to
	if entry, ok := m.selectedEntry(); ok {
		m.beside.Select(entry.Conversation)
	}
}

func (m *model) conversationKey(key tea.KeyPressMsg) {
	name := key.String()
	if presentation.TooSmall(m.width, m.height) {
		// Nobody writes into what cannot be seen.
		if name == "q" {
			m.beginQuit()
		}
		return
	}
	leave := m.pane.Key(key)
	switch {
	case leave && name == "q":
		m.beginQuit()
	case leave:
		m.navigationEpoch++
		m.beside.Back(m.geometry().Split)
	}
}

// mayWrite guards what the conversation sends, as operation.Queue guards an
// action.
func (m *model) mayWrite() error {
	switch {
	case m.sourceInvalid:
		return errors.New("the state root changed; reopen the workbench")
	case m.restartRequired:
		return errors.New("an earlier cleanup is not finished; quit and start again")
	}
	return nil
}

// mayContinue guards the one action of the conversation that starts a task.
func (m *model) mayContinue(ctx context.Context, _ string) error {
	if m.checkContext != nil {
		if err := m.checkContext(ctx); err != nil {
			return err
		}
	}
	if m.mayStart == nil {
		return nil
	}
	return m.mayStart(uidefaults.Command("continue"))
}

func (m *model) failedElsewhere(text string) {
	m.problem = text
	m.addResult(text)
}

// listed is the page as the list shows it now.
func (m *model) listed() ui.Page {
	if m.beside.Open() {
		return table.Essential(m.page)
	}
	return m.page
}

func (m *model) sideWidth() int {
	if m.beside.Open() {
		return presentation.ConversationWidth
	}
	return presentation.DetailsWidth
}

func (m *model) conversationTitle() string { return "Conversation · " + m.pane.TaskID() }

// side is what the pane beside the list shows.
func (m *model) side(layout presentation.Layout) (title, content string) {
	if m.beside.Open() && m.pane.TaskID() != "" {
		return m.conversationTitle(), m.pane.View()
	}
	entry, selected := m.selectedEntry()
	if !selected {
		entry = ui.Entry{Detail: "Select a task to inspect its evidence."}
	}
	return "Task details", details.Details(entry, layout.DetailWidth, layout.BodyHeight)
}

// arrange gives every pane its size after a change.
func (m *model) arrange() {
	m.sizeViewport()
	if !m.beside.Open() {
		return
	}
	layout := m.geometry()
	if layout.Split {
		m.pane.Resize(layout.DetailWidth, layout.BodyHeight)
		return
	}
	m.pane.Resize(layout.ContentWidth, layout.BodyHeight)
}
