package workbench

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/actionmenu"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/chrome"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/list"
	"github.com/hishamkaram/delegation-layer/internal/tui/workbench/internal/pagination"
)

func (m *model) View() tea.View {
	content := m.render()
	view := tea.NewView(content)
	view.AltScreen = true
	return view
}

func (m *model) chrome() chrome.Frame {
	names := make([]string, len(m.sections))
	for i, section := range m.sections {
		names[i] = section.Name
	}
	return chrome.Frame{
		Names: names, Selected: m.selected, Width: m.width, Height: m.height, TableOffset: m.tableOffset,
		Root: m.root, Cwd: m.cwd, Version: m.version, AppliedSearch: m.appliedSearch, PageSearch: m.pageSearch, Strip: m.page.Strip, Problem: m.problem,
		Diagnostics: len(m.diagnostics), Results: len(m.operationResults), Columns: m.listed().Columns,
		HasContent: len(m.page.Entries) > 0 || m.page.Summary != "" || len(m.page.Columns) > 0,
		HasNext:    m.page.Next != "", HasPrevious: len(m.position.Back) > 0, HasCoverage: m.page.Coverage != "",
		Conversing: m.beside.Focused() && m.browsing(),
		Refreshing: m.pageLoad != pagination.Idle, SourceInvalid: m.sourceInvalid, RestartRequired: m.restartRequired,
	}
}

func (m *model) geometry() presentation.Layout {
	frame := m.chrome()
	header, footer := frame.Header(), frame.Footer()
	return presentation.Measure(m.width, m.height, strings.Count(header, "\n")+1, strings.Count(footer, "\n")+1, frame.Columns, m.sideWidth())
}

func (m *model) sizeViewport() {
	layout := m.geometry()
	m.viewport.SetWidth(max(1, layout.ContentWidth))
	m.viewport.SetHeight(max(1, layout.BodyHeight-1))
}

func (m *model) render() string {
	if presentation.TooSmall(m.width, m.height) {
		return "Delegate\nTerminal too small. Resize to at least 38 × 12.\nq quit · Ctrl-C quit"
	}
	frame := m.chrome()
	header, footer := frame.Header(), frame.Footer()
	layout := m.geometry()
	var body string
	switch {
	case m.browsing() && layout.Split:
		title, side := m.side(layout)
		body = presentation.SplitPanel(m.paneTitle(), title, m.body(layout), side, layout)
	case m.browsing() && m.beside.Focused():
		body = presentation.Panel(m.conversationTitle(), m.pane.View(), layout)
	default:
		body = presentation.Panel(m.paneTitle(), m.body(layout), layout)
	}
	return presentation.FitLines(header+"\n"+body+"\n"+footer, m.width, m.height)
}

// browsing reports that nothing covers the list and what is beside it.
func (m *model) browsing() bool {
	return !m.quitting && m.form == nil && !m.searching && !m.actionMenu && !m.showHelp && !m.detail
}

func (m *model) paneTitle() string {
	switch {
	case m.quitting:
		return "Closing"
	case m.form != nil:
		return m.form.Label()
	case m.searching:
		return "Search"
	case m.actionMenu:
		return "Actions"
	case m.showHelp:
		return "Help"
	case m.detail:
		return "Details"
	default:
		return m.sections[m.selected].Name
	}
}

func (m *model) body(layout presentation.Layout) string {
	switch {
	case m.quitting:
		return m.leaving.View(m.tracker.Pending(), m.width, m.height)
	case m.form != nil:
		return m.form.View(layout.ContentWidth, layout.BodyHeight)
	case m.searching:
		return "Search metadata (not prompts, results or logs)\n" + m.search.View() + "\nEnter apply · Esc back"
	case m.actionMenu:
		return actionmenu.Render(m.actions, m.actionCursor, layout)
	case m.showHelp:
		return helpView
	case m.detail:
		return m.viewport.View() + "\nEsc: list · a: actions"
	default:
		return list.Render(m.listed(), m.cursor, m.tableOffset, layout)
	}
}

const helpView = "Delegate terminal workbench\n\nTab / Shift-Tab or 1–4: switch views\nUp/down or j/k: choose a row; Enter: open its conversation; i: details\nConversation: Enter write, Tab next, Esc back; unsent text stays until you quit\na: available actions; /: metadata search; r: refresh; d: diagnostics; o: operation results\nn/p: next/previous page; Esc: back\nc: task history coverage; Left/Right: task columns when narrow\nForms: Tab between fields; Ctrl-S review; Enter confirm\nq outside forms or Ctrl-C: quit without cancelling tasks\n\nAutomatic task views read existing evidence only.\nAdmission, liveness and publication are independent.\nGlobal status filters describe dated observations, not current truth.\nRaw logs are private content, opened explicitly and never indexed.\nScheduler serve/run stays in an independent foreground terminal."
