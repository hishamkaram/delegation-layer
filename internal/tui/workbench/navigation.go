package workbench

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/table"
	"github.com/hishamkaram/delegation-layer/internal/tui/terminal"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	"github.com/hishamkaram/delegation-layer/internal/tui/workbench/internal/form"
	"github.com/hishamkaram/delegation-layer/internal/tui/workbench/internal/operation"
	"github.com/hishamkaram/delegation-layer/internal/tui/workbench/internal/pagination"
)

func (m *model) handleKey(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.quitting {
		return m, m.quitKey(key.String())
	}
	if key.String() == "ctrl+c" {
		m.beginQuit()
		return m, nil
	}
	if m.form != nil {
		result := m.form.Key(key, m.tracker, m.publish, m.completed)
		if result.Close {
			m.form = nil
		}
		if result.Submit != nil {
			m.runPrepared(result.Submit.Action, result.Submit.Request)
		}
		return m, result.Cmd
	}
	if m.searching {
		return m, m.searchKey(key)
	}
	if m.actionMenu {
		return m, m.actionKey(key.String())
	}
	if m.showHelp {
		m.showHelp = false
		return m, nil
	}
	return m, m.browseKey(key)
}

func (m *model) quitKey(key string) tea.Cmd {
	switch key {
	case "f":
		m.forceConfirm = true
	case "esc":
		m.forceConfirm = false
	case "enter":
		if m.forceConfirm {
			m.exitCode = 3
			return tea.Quit
		}
	}
	return nil
}

func (m *model) searchKey(key tea.KeyPressMsg) tea.Cmd {
	switch key.String() {
	case "esc":
		m.search.SetValue(m.appliedSearch)
		m.searching = false
		m.search.Blur()
		return nil
	case "enter":
		m.navigationEpoch++
		m.appliedSearch = m.search.Value()
		m.searching = false
		m.search.Blur()
		m.loadPage(pagination.Position{}, pagination.Change)
		return nil
	}
	var cmd tea.Cmd
	m.search, cmd = m.search.Update(key)
	return cmd
}

func (m *model) actionKey(key string) tea.Cmd {
	switch key {
	case "esc":
		m.actionMenu = false
	case "up", "k":
		m.actionCursor = max(0, m.actionCursor-1)
	case "down", "j":
		m.actionCursor = min(max(0, len(m.actions)-1), m.actionCursor+1)
	case "enter":
		if len(m.actions) == 0 {
			return nil
		}
		action := m.actions[m.actionCursor]
		if action.Disabled != "" {
			m.problem = action.Disabled
			return nil
		}
		m.actionMenu = false
		if len(action.Fields) > 0 || action.Confirm {
			m.form = form.New(action)
			return m.form.Open()
		}
		m.startAction(action, nil)
	}
	return nil
}

func (m *model) browseKey(key tea.KeyPressMsg) tea.Cmd {
	switch key.String() {
	case "q":
		m.beginQuit()
	case "?":
		m.showHelp = true
	case "tab":
		m.selectSection((m.selected + 1) % len(m.sections))
	case "shift+tab":
		m.selectSection((m.selected + len(m.sections) - 1) % len(m.sections))
	case "1", "2", "3", "4":
		m.selectSection(int(key.String()[0] - '1'))
	case "/":
		m.searching = true
		return m.search.Focus()
	case "r":
		m.load()
	case "a":
		m.openActions()
	case "o":
		m.openText("Operation results", strings.Join(m.operationResults, "\n\n────\n\n"))
	case "c":
		m.openCoverage()
	case "d":
		m.openText("Diagnostics", strings.Join(m.diagnostics, "\n\n"))
	case "enter":
		m.openDetail()
	case "esc":
		m.navigationEpoch++
		m.closeDetail()

	}
	return m.navigateBody(key)
}

func (m *model) openCoverage() {
	if !m.detail && m.page.Coverage != "" {
		m.openText("History coverage", m.page.Coverage)
	}
}

func (m *model) openText(title, text string) {
	m.navigationEpoch++
	m.showDetail(nil, title, terminal.Safe(text))
}

func (m *model) navigateBody(key tea.KeyPressMsg) tea.Cmd {
	if m.listKey(key.String()) {
		return nil
	}
	if m.detail {
		var cmd tea.Cmd
		m.viewport, cmd = m.viewport.Update(key)
		return cmd
	}
	return nil
}

func (m *model) listKey(key string) bool {
	if m.detail {
		return false
	}
	switch key {
	case "left", "right":
		if len(m.page.Columns) > 0 {
			delta := 1
			if key == "left" {
				delta = -1
			}
			m.tableOffset = table.ClampOffset(m.page.Columns, m.geometry().ListWidth, m.tableOffset+delta)
		}
	case "up", "k":
		m.navigationEpoch++
		m.cursor = max(0, m.cursor-1)
	case "down", "j":
		m.navigationEpoch++
		m.cursor = min(max(0, len(m.page.Entries)-1), m.cursor+1)
	case "n", "p":
		if position, ok := m.position.Destination(key, m.page.Next, m.pageLoad, m.pageSearch == m.appliedSearch); ok {
			m.navigatePage(position)
		}
	default:
		return false
	}
	return true
}

func (m *model) navigatePage(position pagination.Position) {
	m.navigationEpoch++
	m.loadPage(position, pagination.Change)
}

func (m *model) runPrepared(action ui.Action, request app.Arguments) {
	owner := operation.Context{Tracker: m.tracker, Publish: m.publish, Check: m.checkContext, Epoch: m.navigationEpoch, Section: m.selected, Invalid: m.sourceInvalid, Restart: m.restartRequired}
	if problem := m.operations.Start(owner, action, request); problem != "" {
		m.problem = problem
	}
}
