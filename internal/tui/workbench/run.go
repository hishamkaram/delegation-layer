package workbench

import (
	"context"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/report"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/terminal"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	"github.com/hishamkaram/delegation-layer/internal/tui/workbench/internal/interrupt"
	"github.com/hishamkaram/delegation-layer/internal/tui/workbench/internal/reconciliation"
	"github.com/hishamkaram/delegation-layer/internal/tui/workbench/internal/shutdown"
	"golang.org/x/sys/unix"
)

type Options struct {
	CheckContext       func(context.Context) error
	Close              func() error
	Root, Cwd, Version string
	Environment        []string
	Input              *os.File
	Output, Error      io.Writer
	Sections           []ui.Section
	Start              func(*session.Tracker, func(tea.Msg)) error
}

// Run owns the terminal and signals. Every infrastructure/task operation keeps
// its original owner. Only this process exiting ends an unresolved UI effect.
func Run(options Options) int {
	if options.Error == nil {
		options.Error = io.Discard
	}
	descriptor, ok := options.Output.(interface{ Fd() uintptr })
	if options.Input == nil || !ok || !term.IsTerminal(options.Input.Fd()) || !term.IsTerminal(descriptor.Fd()) {
		return report.Error(options.Error, "tui requires terminal stdin and stdout; use the ordinary commands for scripts", 2)
	}
	if len(options.Sections) == 0 {
		return report.Error(options.Error, "terminal workbench has no views", 1)
	}
	tracker := session.New(context.Background())
	m := newModel(options.Sections, options.Root, options.Cwd, options.Version, tracker, nil)
	m.onStart = options.Start
	m.checkContext = options.CheckContext
	p := tea.NewProgram(m, tea.WithInput(options.Input), tea.WithOutput(options.Output), tea.WithEnvironment(options.Environment), tea.WithoutSignalHandler())
	m.publish = p.Send
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	done, joined := make(chan struct{}), make(chan os.Signal, 1)
	go interrupt.Watch(signals, done, joined, p.Send)
	_, runErr := p.Run()
	signal.Stop(signals)
	close(done)
	evidence := shutdown.Evidence{Signal: <-joined}
	if evidence.Signal != syscall.SIGHUP && shutdown.InputHangupError(runErr, options.Input) {
		evidence.InputHangup, evidence.ObservationError = shutdown.PollInputHangup(options.Input, unix.Poll)
	}
	tracker.Stop()
	return finishRun(options, m, tracker, runErr, evidence)
}

func finishRun(options Options, m *model, tracker *session.Tracker, runErr error, evidence shutdown.Evidence) int {
	// Renderer cancellation has already restored the terminal. Give cooperative
	// readers a bounded join; application Effects receive no new cancellation.
	joinContext, cancelJoin := context.WithTimeout(context.Background(), 2*time.Second)
	joinErr := tracker.JoinReads(joinContext)
	cancelJoin()
	state := tracker.Snapshot()
	code, runErr := evidence.ExitDecision(m.exitCode, runErr, options.Input)
	if len(state.Pending) == 0 && options.Close != nil {
		if err := options.Close(); err != nil {
			code = report.Error(options.Error, terminal.Safe(err.Error()), 1)
		}
	}
	code = shutdown.PendingCode(code, len(state.Pending))
	var writeErr error
	m.restartRequired, writeErr = reconciliation.Write(options.Error, tracker, state, joinErr, m.restartRequired)
	if writeErr != nil {
		return 1
	}
	if runErr != nil {
		return report.Error(options.Error, terminal.Safe(runErr.Error()), code)
	}
	return code
}
