// Package host runs one screen in the person's terminal. It owns the terminal,
// the signals and the orderly end, and reports how the run ended. The caller
// decides which exit code that means.
package host

import (
	"context"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/host/internal/interrupt"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/host/internal/reconciliation"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/host/internal/shutdown"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/report"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/terminal"
	"golang.org/x/sys/unix"
)

// Interrupted tells the screen that a signal asks it to close. Force follows a
// second signal or the end of the grace period; the screen then quits at once.
type Interrupted struct{ Force bool }

// Leaving is what the screen decided before its terminal closed.
type Leaving struct {
	// Forced means that the person did not wait for unfinished operations.
	Forced bool
	// RestartRequired means that a finished operation kept custody of a failed cleanup.
	RestartRequired bool
}

type Screen interface {
	tea.Model
	Leaving() Leaving
	// Shutdown starts what the screen still has to save. It also runs after a
	// screen that ended by itself, and then does nothing more.
	Shutdown()
}

type Options struct {
	Environment []string
	Input       *os.File
	Output      io.Writer
	Error       io.Writer
	// Close releases what the screen read from. It runs only if nothing still uses it.
	Close func() error
}

// Ending reports how the run ended. Its faults are already written to Error.
type Ending struct {
	// Signal is the exit status of the signal or closed window that ended the run, or 0.
	Signal  int
	Forced  bool
	Fault   bool
	Pending int
	// Failed counts finished operations whose error the screen did not settle.
	Failed int
}

// Interactive reports whether a screen can run on these streams.
func Interactive(input *os.File, output io.Writer) bool {
	descriptor, ok := output.(interface{ Fd() uintptr })
	return input != nil && ok && term.IsTerminal(input.Fd()) && term.IsTerminal(descriptor.Fd())
}

// Run owns the terminal and signals until the screen ends. Every operation
// keeps its original owner. Only this process exiting ends an unresolved one.
func Run(options Options, tracker *session.Tracker, open func(publish func(tea.Msg)) Screen) Ending {
	var program *tea.Program
	screen := open(func(message tea.Msg) { program.Send(message) })
	program = tea.NewProgram(screen, tea.WithInput(options.Input), tea.WithOutput(options.Output), tea.WithEnvironment(options.Environment), tea.WithoutSignalHandler())
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	done, joined := make(chan struct{}), make(chan os.Signal, 1)
	go interrupt.Watch(signals, done, joined, func(force bool) { program.Send(Interrupted{Force: force}) })
	_, runErr := program.Run()
	signal.Stop(signals)
	close(done)
	evidence := shutdown.Evidence{Signal: <-joined}
	if evidence.Signal != syscall.SIGHUP && shutdown.InputHangupError(runErr, options.Input) {
		evidence.InputHangup, evidence.ObservationError = shutdown.PollInputHangup(options.Input, unix.Poll)
	}
	screen.Shutdown()
	tracker.Stop()
	return finish(options, tracker, screen.Leaving(), runErr, evidence)
}

func finish(options Options, tracker *session.Tracker, leaving Leaving, runErr error, evidence shutdown.Evidence) Ending {
	// The terminal is already restored. Give cooperative readers a bounded
	// join; application effects receive no new cancellation.
	joinContext, cancelJoin := context.WithTimeout(context.Background(), 2*time.Second)
	joinErr := tracker.JoinReads(joinContext)
	if joinErr == nil && !leaving.Forced {
		// A terminal that is gone did not let the screen wait for its last saves.
		// What is still pending after this is reported below.
		tracker.Join(joinContext)
	}
	cancelJoin()
	state := tracker.Snapshot()
	ending := Ending{Signal: evidence.Status(), Forced: leaving.Forced, Pending: len(state.Pending)}
	ending.Fault, runErr = evidence.Failure(runErr, options.Input)
	for _, completion := range state.Completed {
		if completion.Err != nil {
			ending.Failed++
		}
	}
	if ending.Pending == 0 && options.Close != nil {
		if err := options.Close(); err != nil {
			ending.Fault = true
			report.Error(options.Error, terminal.Safe(err.Error()), 1)
		}
	}
	if err := reconciliation.Write(options.Error, tracker, state, joinErr, leaving.RestartRequired); err != nil {
		ending.Fault = true
		return ending
	}
	if runErr != nil && report.Error(options.Error, terminal.Safe(runErr.Error()), 0) != 0 {
		ending.Fault = true
	}
	return ending
}
