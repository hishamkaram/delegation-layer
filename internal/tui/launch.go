// Package tui is the explicit terminal frontend. Existing application owners
// remain authoritative for every operation and all durable state.
package tui

import (
	"context"
	"fmt"
	"io"
	"os"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/installationupgrade/entry"
	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	"github.com/hishamkaram/delegation-layer/internal/history"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
	"github.com/hishamkaram/delegation-layer/internal/tui/browse"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/diagnostics"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/historysection"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/report"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/worker"
	"github.com/hishamkaram/delegation-layer/internal/tui/schedules"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/system"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks"
	"github.com/hishamkaram/delegation-layer/internal/tui/teams"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	"github.com/hishamkaram/delegation-layer/internal/tui/workbench"
)

// Launch composes a terminal frontend, never a new task or scheduler owner.
// mayStart says why this process must not start new work in the root. An update
// while the screen is open can take that away.
func Launch(a app.Arguments, deps app.Dependencies, mayStart func(root string) error, input *os.File, output, stderr io.Writer) int {
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		return report.Error(stderr, err.Error(), 2)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return report.Error(stderr, err.Error(), 1)
	}
	a.Root = root
	if deps.Environment == nil {
		deps.Environment = os.Environ()
	}
	if deps.Catalog.IsZero() {
		deps.Catalog = nativecatalog.New()
	}
	registry := deps.Catalog.Registry()
	if deps.PredicateRegistry != nil {
		registry = deps.PredicateRegistry()
	}
	historySession := browse.New(history.Options{Root: root, Environment: deps.Environment, Registry: registry, Converters: deps.Catalog})
	sink := diagnostics.New()
	deps.ReportDiagnostic = sink.Report
	backend := app.NewWorkbench(deps)
	taskSection := historysection.New(backend, a, cwd, historySession)
	sections := []ui.Section{taskSection, teams.NewSection(backend, a, cwd), schedules.NewSection(backend, a, cwd), system.NewSection(backend, a, cwd)}
	options := workbench.Options{Root: root, Cwd: cwd, Version: deps.PublisherVersion, Environment: deps.Environment, Input: input, Output: output, Error: stderr, Sections: sections, Conversations: backend, Base: a}
	options.Start = func(tracker *session.Tracker, publish func(tea.Msg)) error {
		_, sinkErr := tracker.Start(session.Read, session.Reference{Description: "diagnostic display"}, func(ctx context.Context) error { return sink.Drain(ctx, publish) }, func(_ uint64, err error) { publish(worker.Finished{Err: err}) })
		if sinkErr != nil {
			return sinkErr
		}
		_, err := tracker.Start(session.Read, session.Reference{Description: "history reconciliation"}, func(ctx context.Context) error { return historySession.Maintain(ctx, sink.Report) }, func(_ uint64, err error) { publish(worker.Finished{Err: err}) })
		return err
	}
	options.CheckContext = historySession.AssertBinding
	options.MayStart = startRule(root, mayStart)
	options.Close = historySession.Close
	code := workbench.Run(options)
	sink.Close()
	return code
}

// startRule asks for the requests that start new local work, as the command
// line does before it runs them. Answering or stopping a task needs no leave.
func startRule(root string, mayStart func(root string) error) func(app.Arguments) error {
	return func(request app.Arguments) error {
		if !entry.Active(request.Values) {
			return nil
		}
		if refused := mayStart(root); refused != nil {
			return fmt.Errorf("%w; quit and run delegate tui again", refused)
		}
		return nil
	}
}

var _ tasks.Backend = (*app.Workbench)(nil)
