package attach

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/diagnostics"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/host"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/leaving"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/worker"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation"
	"github.com/hishamkaram/delegation-layer/internal/tui/presentation/style"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
)

const keptDiagnostics = 50

type opening struct{}

// screen is the terminal around one conversation.
type screen struct {
	taskID, root  string
	tracker       *session.Tracker
	publish       func(tea.Msg)
	sink          *diagnostics.Sink
	pane          *conversation.Pane
	width, height int
	closing       bool
	leaving       leaving.State
	// diagnostics are printed once the screen is gone.
	diagnostics []string
}

func newScreen(taskID string, options conversation.Options, sink *diagnostics.Sink) *screen {
	return &screen{taskID: taskID, root: options.Base.Root, tracker: options.Tracker, publish: options.Publish, sink: sink, pane: conversation.New(options)}
}

func (s *screen) Leaving() host.Leaving {
	return host.Leaving{Forced: s.leaving.Forced(), RestartRequired: s.pane.RestartRequired()}
}

func (s *screen) Init() tea.Cmd { return func() tea.Msg { return opening{} } }

func (s *screen) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := message.(type) {
	case opening:
		s.open()
	case tea.WindowSizeMsg:
		s.width, s.height = msg.Width, msg.Height
		s.pane.Resize(msg.Width, msg.Height-1)
	case tea.KeyPressMsg:
		cmd = s.key(msg)
	case host.Interrupted:
		s.leave()
		if msg.Force {
			return s, tea.Quit
		}
	case diagnostics.Message:
		s.diagnostics = append(s.diagnostics, msg.Text)
		s.diagnostics = s.diagnostics[max(0, len(s.diagnostics)-keptDiagnostics):]
	case worker.Finished:
	default:
		var own bool
		if cmd, own = s.pane.Update(message); !own {
			cmd = s.input(message)
		}
		// A task that cannot be read at all leaves nothing to look at.
		if outcome := s.pane.Outcome(); !s.closing && !outcome.Shown && outcome.Failure != "" {
			s.leave()
		}
	}
	if s.closing && len(s.tracker.Pending()) == 0 {
		return s, tea.Quit
	}
	return s, cmd
}

// input takes what is not a key. Nobody pastes into what cannot be seen.
func (s *screen) input(message tea.Msg) tea.Cmd {
	if _, pasted := message.(tea.PasteMsg); pasted && presentation.TooSmall(s.width, s.height) {
		return nil
	}
	return s.pane.Input(message)
}

func (s *screen) open() {
	if s.closing {
		return
	}
	_, err := s.tracker.Start(session.Read, session.Reference{Description: "diagnostic display"}, func(ctx context.Context) error {
		return s.sink.Drain(ctx, s.publish)
	}, func(uint64, error) { s.publish(worker.Finished{}) })
	if err != nil {
		s.diagnostics = append(s.diagnostics, err.Error())
	}
	s.pane.Open(s.taskID)
}

func (s *screen) key(key tea.KeyPressMsg) tea.Cmd {
	switch {
	case s.closing:
		if s.leaving.Key(key.String()) {
			return tea.Quit
		}
		return nil
	case key.String() == "ctrl+c":
		s.leave()
		return nil
	case presentation.TooSmall(s.width, s.height):
		// Nobody writes into what cannot be seen.
		if key.String() == "esc" {
			s.leave()
		}
		return nil
	}
	cmd, leave := s.pane.Key(key)
	if leave {
		s.leave()
	}
	return cmd
}

// leave ends the watch. A save that runs is finished first.
func (s *screen) leave() {
	s.closing = true
	s.pane.Shutdown()
	s.tracker.Stop()
}

func (s *screen) View() tea.View {
	view := tea.NewView(presentation.FitLines(s.render(), s.width, s.height))
	view.AltScreen = true
	return view
}

func (s *screen) render() string {
	switch {
	case s.closing:
		return s.leaving.View(s.tracker.Pending(), s.width, s.height)
	case presentation.TooSmall(s.width, s.height):
		return "Delegate\nTerminal too small. Resize to at least 38 × 12.\nEsc leave"
	}
	return strings.Join([]string{style.Accent(style.OneLine("Task "+s.pane.TaskID()+" · "+s.root, s.width)), s.pane.View()}, "\n")
}
