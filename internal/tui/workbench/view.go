package workbench

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/actionmenu"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/chrome"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/closing"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/details"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/list"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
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
		Diagnostics: len(m.diagnostics), Results: len(m.operationResults), Columns: m.page.Columns,
		HasContent: len(m.page.Entries) > 0 || m.page.Summary != "" || len(m.page.Columns) > 0,
		HasNext:    m.page.Next != "", HasPrevious: len(m.position.Back) > 0, HasCoverage: m.page.Coverage != "",
		Refreshing: m.pageLoad != pagination.Idle, SourceInvalid: m.sourceInvalid, RestartRequired: m.restartRequired,
	}
}

func (m *model) geometry() presentation.Layout {
	frame := m.chrome()
	header, footer := frame.Header(), frame.Footer()
	return presentation.Measure(m.width, m.height, strings.Count(header, "\n")+1, strings.Count(footer, "\n")+1, m.page.Columns)
}

func (m *model) sizeViewport() {
	layout := m.geometry()
	m.viewport.SetWidth(max(1, layout.ContentWidth))
	m.viewport.SetHeight(max(1, layout.BodyHeight-1))
}

func (m *model) render() string {
	if m.width < 38 || m.height < 12 {
		return "Delegate\nTerminal too small. Resize to at least 38 × 12.\nq quit · Ctrl-C quit"
	}
	frame := m.chrome()
	header, footer := frame.Header(), frame.Footer()
	layout := m.geometry()
	content := m.body(layout)
	var body string
	if layout.Split && m.listVisible() {
		entry, selected := m.selectedEntry()
		if !selected {
			entry = ui.Entry{Detail: "Select a task to inspect its evidence."}
		}
		details := details.Details(entry, layout.DetailWidth, layout.BodyHeight)
		body = presentation.SplitPanel(m.paneTitle(), "Task details", content, details, layout)
	} else {
		body = presentation.Panel(m.paneTitle(), content, layout)
	}
	return presentation.FitLines(header+"\n"+body+"\n"+footer, m.width, m.height)
}

func (m *model) listVisible() bool {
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
		if m.forceConfirm {
			return closing.Render(m.tracker.Pending(), m.width, m.height) + "\n\nEnter: force exit and print reconciliation references\nEsc: keep waiting"
		}
		return closing.Render(m.tracker.Pending(), m.width, m.height)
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
		return list.Render(m.page, m.cursor, m.tableOffset, layout)
	}
}

const helpView = "Delegate terminal workbench\n\nTab / Shift-Tab or 1–4: switch views\nUp/down or j/k: choose a row; Enter: open details\na: available actions; /: metadata search; r: refresh; d: diagnostics; o: operation results\nn/p: next/previous page; Esc: back\nc: task history coverage; Left/Right: task columns when narrow\nForms: Tab between fields; Ctrl-S review; Enter confirm\nq outside forms or Ctrl-C: quit without cancelling tasks\n\nAutomatic task views read existing evidence only.\nAdmission, liveness and publication are independent.\nGlobal status filters describe dated observations, not current truth.\nRaw logs are private content, opened explicitly and never indexed.\nScheduler serve/run stays in an independent foreground terminal."
