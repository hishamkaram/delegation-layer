package workbench

import (
	"context"

	"charm.land/bubbles/v2/textinput"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/diagnostics"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/host"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/leaving"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/worker"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/details"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/table"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/terminal"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	"github.com/hishamkaram/delegation-layer/internal/tui/workbench/internal/beside"
	"github.com/hishamkaram/delegation-layer/internal/tui/workbench/internal/form"
	"github.com/hishamkaram/delegation-layer/internal/tui/workbench/internal/operation"
	"github.com/hishamkaram/delegation-layer/internal/tui/workbench/internal/pagination"
	"github.com/hishamkaram/delegation-layer/internal/tui/workbench/internal/refresh"
)

type (
	loadedMsg struct {
		generation uint64
		section    int
		page       ui.Page
		search     string
		position   pagination.Position
		err        error
	}
)

type (
	initMsg struct{}
)

type model struct {
	navigationEpoch    uint64
	operationResults   []string
	checkContext       func(context.Context) error
	mayStart           func(app.Arguments) error
	onStart            func(*session.Tracker, func(tea.Msg)) error
	sections           []ui.Section
	tracker            *session.Tracker
	publish            func(tea.Msg)
	root, cwd, version string
	width, height      int
	selected, cursor   int
	generation         uint64
	page               ui.Page
	pageLoad           pagination.Kind
	cancelLoad         context.CancelFunc
	search             textinput.Model
	searching          bool
	appliedSearch      string
	pageSearch         string
	tableOffset        int
	position           pagination.Position
	detail             bool
	detailEntry        *ui.Entry
	viewport           viewport.Model
	form               *form.State
	actions            []ui.Action
	actionCursor       int
	actionMenu         bool
	message, problem   string
	operations         operation.Queue
	restartRequired    bool
	sourceInvalid      bool
	quitting           bool
	leaving            leaving.State
	showHelp           bool
	diagnostics        []string
	pane               *conversation.Pane
	beside             beside.Panel
}

func newModel(options Options, tracker *session.Tracker, publish func(tea.Msg)) *model {
	search := textinput.New()
	search.Placeholder = "Search metadata across history"
	search.CharLimit = 1024
	detailViewport := viewport.New()
	detailViewport.SoftWrap = true
	m := &model{
		sections: options.Sections, root: options.Root, cwd: options.Cwd, version: options.Version, tracker: tracker, publish: publish,
		onStart: options.Start, checkContext: options.CheckContext, mayStart: options.MayStart, search: search, viewport: detailViewport, operations: operation.New(),
	}
	m.pane = conversation.New(conversation.Options{
		Backend: options.Conversations, Tracker: tracker, Publish: publish, Base: options.Base, Author: author.TUI,
		MayWrite: m.mayWrite, MayContinue: m.mayContinue, Elsewhere: m.failedElsewhere,
	})
	m.beside = beside.New(m.pane)
	return m
}

func (m *model) Leaving() host.Leaving {
	return host.Leaving{Forced: m.leaving.Forced(), RestartRequired: m.restartRequired}
}

func (m *model) Init() tea.Cmd { return func() tea.Msg { return initMsg{} } }
func (m *model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := message.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
	case tea.KeyPressMsg:
		_, cmd = m.handleKey(msg)
	default:
		cmd = m.workerMessage(message)
	}
	m.arrange()
	if m.quitting && len(m.tracker.Pending()) == 0 {
		return m, tea.Quit
	}
	return m, cmd
}

func (m *model) workerMessage(message tea.Msg) tea.Cmd {
	switch msg := message.(type) {
	case initMsg:
		m.initialize()
	case loadedMsg:
		m.loaded(msg)
	case operation.Result:
		m.actionDone(msg)
	case form.PreviewResult:
		m.form.PreviewDone(msg)
	case worker.Finished:
		m.workerFinished(msg.Err)
	case refresh.Tick:
		m.refreshTick()
	case host.Interrupted:
		if msg.Force {
			return tea.Quit
		}
		m.beginQuit()
	case diagnostics.Message:
		m.addDiagnostic(msg)
	default:
		if !m.pane.Update(message) {
			return m.inputMessage(message)
		}
		m.restartRequired = m.restartRequired || m.pane.RestartRequired()
	}
	return nil
}

func (m *model) workerFinished(err error) {
	if err != nil && !m.quitting {
		m.problem = err.Error()
	}
}

func (m *model) refreshTick() {
	if m.sourceInvalid {
		return
	}
	if !m.quitting && m.form == nil && !m.actionMenu && !m.searching && !m.detail && m.pageLoad == pagination.Idle {
		m.load()
	}
}

func (m *model) addDiagnostic(msg diagnostics.Message) {
	if msg.RootInvalid {
		m.invalidateContext()
	}
	text := msg.Text
	m.diagnostics = append(m.diagnostics, text)
	if len(m.diagnostics) > 50 {
		m.diagnostics = m.diagnostics[len(m.diagnostics)-50:]
	}
}

func (m *model) resize(width, height int) {
	m.width, m.height = width, height
	m.search.SetWidth(max(1, m.geometry().ContentWidth-2))
	if !m.beside.Focused() && !m.geometry().Split {
		m.beside.Hide()
	}
	m.tableOffset = table.ClampOffset(m.listed().Columns, m.geometry().ListWidth, m.tableOffset)
	m.arrange()
}

func (m *model) beginQuit() {
	m.quitting = true
	m.form = nil
	m.actionMenu = false
	if m.cancelLoad != nil {
		m.cancelLoad()
	}
	m.Shutdown()
	m.tracker.Stop()
}

func (m *model) Shutdown() { m.pane.Shutdown() }

func (m *model) selectedEntry() (ui.Entry, bool) {
	if m.cursor < 0 || m.cursor >= len(m.page.Entries) {
		return ui.Entry{}, false
	}
	return m.page.Entries[m.cursor], true
}

func (m *model) selectSection(index int) {
	if index < 0 || index >= len(m.sections) {
		return
	}
	m.navigationEpoch++
	m.beside.Hide()
	m.selected = index
	m.tableOffset = 0
	m.resetPage()
	m.closeDetail()
	m.problem = ""
	m.load()
}

func (m *model) openDetail() {
	m.navigationEpoch++
	if entry, ok := m.selectedEntry(); ok {
		m.showDetail(&entry, "", details.DetailText(entry))
	}
}

// showDetail owns the displayed snapshot and its optional row-action context.
// Refreshes can replace page rows, but cannot change an open detail's targets.
func (m *model) showDetail(entry *ui.Entry, message, content string) {
	m.detailEntry = nil
	if entry != nil {
		snapshot := *entry
		snapshot.Actions = append([]ui.Action(nil), entry.Actions...)
		m.detailEntry = &snapshot
	}
	m.detail = true
	m.message = message
	m.sizeViewport()
	m.viewport.SetContent(content)
	m.viewport.GotoTop()
}

func (m *model) closeDetail() {
	m.detail = false
	m.detailEntry = nil
	m.message = ""
}

func (m *model) openActions() {
	m.navigationEpoch++
	m.actions = append([]ui.Action(nil), m.sections[m.selected].Actions...)
	m.actions = append(m.actions, m.page.Actions...)
	if m.detail {
		if m.detailEntry != nil {
			m.actions = append(m.actions, m.detailEntry.Actions...)
		}
	} else if entry, ok := m.selectedEntry(); ok {
		m.actions = append(m.actions, entry.Actions...)
	}
	m.actionCursor = 0
	m.actionMenu = true
}

func (m *model) actionDone(msg operation.Result) {
	m.operations.Complete(msg.Key)
	m.applyDisposition(msg)
	if m.quitting {
		// The tracker keeps the full Effect disposition until the single
		// post-terminal writer reports it, including errors and cleanup custody.
		return
	}
	body := msg.Feedback.Body
	if len(body) > 64<<10 {
		body = body[:64<<10] + "\n[Display limited to 64 KiB]"
	}
	record := msg.Reference.Description + "\n" + body
	if msg.Feedback.Err != nil {
		record += "\nError: " + msg.Feedback.Err.Error()
	}
	m.addResult(record)
	m.tracker.Acknowledge(msg.OperationID)
	if msg.Epoch != m.navigationEpoch || msg.Section != m.selected || m.form != nil || m.actionMenu || m.searching || m.showHelp {
		return
	}
	if msg.Feedback.Err != nil {
		m.problem = msg.Feedback.Err.Error()
	} else {
		m.problem = ""
	}
	m.showDetail(nil, body, terminal.Safe(body))
}

func (m *model) addResult(record string) {
	m.operationResults = append(m.operationResults, record)
	if len(m.operationResults) > 50 {
		m.operationResults = m.operationResults[len(m.operationResults)-50:]
	}
}

func (m *model) applyDisposition(msg operation.Result) {
	if msg.Feedback.ContextInvalid {
		m.invalidateContext()
	}
	if msg.Feedback.RestartRequired {
		m.restartRequired = true
	}
	if msg.Feedback.ResetPage && msg.Section == m.selected && !m.quitting {
		m.resetPage()
		m.load()
	}
}

func (m *model) startAction(action ui.Action, requestValues []string) {
	request, err := action.Prepare(requestValues)
	if err != nil {
		m.problem = err.Error()
		return
	}
	m.runPrepared(action, request)
}

func (m *model) initialize() {
	if m.quitting {
		return
	}
	if err := refresh.Start(m.tracker, m.publish); err != nil {
		m.problem = err.Error()
	}
	if m.onStart != nil {
		if err := m.onStart(m.tracker, m.publish); err != nil {
			m.problem = err.Error()
		}
	}
	m.load()
}

func (m *model) inputMessage(message tea.Msg) tea.Cmd {
	if m.form != nil && m.form.Editing() {
		return m.form.Input(message)
	}
	if m.searching {
		var cmd tea.Cmd
		m.search, cmd = m.search.Update(message)
		return cmd
	}
	// Nobody writes into what cannot be seen.
	if pasted, ok := message.(tea.PasteMsg); ok && m.beside.Focused() && !presentation.TooSmall(m.width, m.height) {
		m.pane.Paste(pasted.Content)
	}
	return nil
}

func (m *model) invalidateContext() {
	if m.sourceInvalid {
		return
	}
	m.sourceInvalid = true
	m.cancelPageLoad()
}
