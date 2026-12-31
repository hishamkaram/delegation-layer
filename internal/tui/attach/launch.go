// Package attach shows one task in the terminal as a conversation.
package attach

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/continuationview"
	"github.com/hishamkaram/delegation-layer/internal/app/shellword"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
	"github.com/hishamkaram/delegation-layer/internal/tui/conversation"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/diagnostics"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/host"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/report"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/terminal"
)

const (
	exitFault   = 1
	exitInvalid = 2
)

// Launch shows the task until the person leaves. It never stops the task.
// mayStart says why this process must not start a task in the root.
func Launch(a app.Arguments, deps app.Dependencies, mayStart func(root string) error, input *os.File, output, stderr io.Writer) int {
	if !host.Interactive(input, output) {
		return report.Error(stderr, "attach shows a conversation and needs a terminal; add --json to read the task from a program", exitInvalid)
	}
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		return report.Error(stderr, err.Error(), exitInvalid)
	}
	if deps.Environment == nil {
		deps.Environment = os.Environ()
	}
	sink := diagnostics.New()
	deps.ReportDiagnostic = sink.Report
	explicit := a.Root
	a.Root = root
	unchanged, tracker := pin(root), session.New(context.Background())
	var shown *screen
	ending := host.Run(host.Options{Environment: deps.Environment, Input: input, Output: output, Error: stderr}, tracker, func(publish func(tea.Msg)) host.Screen {
		shown = newScreen(a.TaskID, options(app.NewWorkbench(deps), a, tracker, publish, unchanged, mayStart), sink)
		return shown
	})
	sink.Close()
	outcome := shown.pane.Outcome()
	for _, line := range append(shown.diagnostics, farewell(outcome, a.TaskID, explicit, root)...) {
		if _, err := fmt.Fprintln(stderr, terminal.Safe(line)); err != nil {
			return exitFault
		}
	}
	return exitCode(ending, outcome)
}

// options says what the conversation may do in the state root of a.
func options(backend conversation.Backend, a app.Arguments, tracker *session.Tracker, publish func(tea.Msg), unchanged func() error, mayStart func(root string) error) conversation.Options {
	return conversation.Options{
		Backend: backend, Tracker: tracker, Publish: publish, Base: a, Author: author.TUI,
		MayContinue: func(_ context.Context, taskID string) error {
			if refused := errors.Join(unchanged(), mayStart(a.Root)); refused != nil {
				return fmt.Errorf("%w; run %s", refused, continuationview.Command(a.Root, taskID, "", nil))
			}
			return nil
		},
	}
}

// pin returns a check that the path still names the directory it names now.
func pin(root string) (unchanged func() error) {
	before, beforeErr := os.Stat(root)
	return func() error {
		now, err := os.Stat(root)
		if err = errors.Join(beforeErr, err); err != nil {
			return err
		}
		if !os.SameFile(before, now) {
			return errors.New("the state root was replaced")
		}
		return nil
	}
}

// farewell says what a person may want to know after the screen is gone. A task
// that it never showed may not exist, unless the screen itself started it.
func farewell(outcome conversation.Outcome, asked, explicit, root string) []string {
	var lines []string
	if outcome.Failure != "" {
		lines = append(lines, "delegate: "+outcome.Failure)
	}
	switch {
	case !outcome.Shown && (outcome.TaskID == asked || outcome.TaskID == ""):
	case outcome.Resumable:
		lines = append(lines, "To continue later: "+continuationview.Command(root, outcome.TaskID, "", nil))
	case outcome.Collect:
		lines = append(lines, "To save its result: "+command("collect", outcome.TaskID, explicit))
	case outcome.Ended:
	case outcome.Failure != "":
		// Nobody knows whether the task goes on.
		lines = append(lines, "To look again: "+command("attach", outcome.TaskID, explicit))
	default:
		lines = append(lines, "The task goes on without you. To come back: "+command("attach", outcome.TaskID, explicit))
	}
	return lines
}

func command(name, id, explicit string) string {
	if explicit == "" {
		return "delegate " + name + " " + id
	}
	return "delegate " + name + " " + id + " --root " + shellword.Quote(explicit)
}

// exitCode puts a fault first, then the signal that ended the screen, then what
// may be unfinished, then how the watch ended.
func exitCode(ending host.Ending, outcome conversation.Outcome) int {
	switch {
	case ending.Fault:
		return exitFault
	case ending.Signal != 0 && !ending.Forced:
		return ending.Signal
	case ending.Pending > 0 || ending.Failed > 0:
		return exitFault
	}
	return outcome.Exit
}
