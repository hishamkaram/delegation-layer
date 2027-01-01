package workbench

import (
	"context"
	"io"
	"os"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/host"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/report"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

type Options struct {
	CheckContext func(context.Context) error
	// MayStart says why this process must not run a request that starts new work.
	// It may read files, so it runs beside the screen. It may be nil.
	MayStart           func(app.Arguments) error
	Close              func() error
	Root, Cwd, Version string
	Environment        []string
	Input              *os.File
	Output, Error      io.Writer
	Sections           []ui.Section
	// Conversations and Base serve the tasks that rows open as conversations.
	Conversations conversation.Backend
	Base          app.Arguments
	Start         func(*session.Tracker, func(tea.Msg)) error
}

// Run shows the workbench in the terminal until the person leaves it.
func Run(options Options) int {
	if options.Error == nil {
		options.Error = io.Discard
	}
	if !host.Interactive(options.Input, options.Output) {
		return report.Error(options.Error, "tui requires terminal stdin and stdout; use the ordinary commands for scripts", 2)
	}
	if len(options.Sections) == 0 {
		return report.Error(options.Error, "terminal workbench has no views", 1)
	}
	tracker := session.New(context.Background())
	return exitCode(host.Run(host.Options{
		Environment: options.Environment, Input: options.Input, Output: options.Output, Error: options.Error, Close: options.Close,
	}, tracker, func(publish func(tea.Msg)) host.Screen {
		return newModel(options, tracker, publish)
	}))
}

// exitCode puts a fault first. A person's choice not to wait comes before the
// signal that asked for the end, and counts only if something was unfinished.
func exitCode(ending host.Ending) int {
	switch {
	case ending.Fault:
		return 1
	case ending.Signal != 0 && !ending.Forced:
		return ending.Signal
	case ending.Pending > 0:
		return 3
	}
	return 0
}
