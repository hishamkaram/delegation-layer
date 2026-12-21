package project

import (
	"context"
	"fmt"
	"sync"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/teams/internal/teamrun"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uidefaults "github.com/hishamkaram/delegation-layer/internal/tui/ui/defaults"
	uifield "github.com/hishamkaram/delegation-layer/internal/tui/ui/field"
)

// Selection is owned by this Team view session. Only a successfully
// validated Select action publishes it; loads read immutable snapshots and
// freeze both paths into row actions. The mutex also protects context changes
// against background loads; no persisted or execution-root state lives here.
type Selection struct {
	mu        sync.RWMutex
	cwd, root string
	version   uint64
}

func New(cwd string) *Selection { return &Selection{cwd: cwd} }

type Snapshot struct {
	Cwd, Root string
	Version   uint64
}

func (p *Selection) Current() Snapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return Snapshot{p.cwd, p.root, p.version}
}

func (p *Selection) publish(cwd, root string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cwd, p.root = cwd, root
	p.version++
}

func (p *Selection) Action(backend teamrun.Backend, root string) ui.Action {
	selected := p.Current()
	a := uidefaults.Scoped(root, "teams", "list")
	a.Cwd, a.ProjectRoot = selected.Cwd, selected.Root
	return ui.Action{
		ID: "team-project-context", Label: "Select Team project", Description: "Validate an explicit project context for Team listing and new actions. Existing row actions keep their original project.", Arguments: a, Kind: session.Read,
		Fields: Fields(selected.Cwd, selected.Root), Run: func(ctx context.Context, a app.Arguments) ui.Feedback {
			if a.Cwd == "" {
				return ui.Feedback{Err: fmt.Errorf("choose an explicit project directory")}
			}
			response, err := backend.Teams(ctx, a, nil)
			if err != nil {
				return ui.Feedback{Err: err}
			}
			for _, diagnostic := range response.Diagnostics {
				if diagnostic.Code == "project_context" {
					return ui.Feedback{Err: fmt.Errorf("%s", diagnostic.Message)}
				}
			}
			if err := ctx.Err(); err != nil {
				return ui.Feedback{Err: err}
			}
			p.publish(a.Cwd, a.ProjectRoot)
			return ui.Feedback{Title: "Team project selected", Body: a.Cwd, ResetPage: true}
		},
	}
}

func Fields(cwd, root string) []ui.Field {
	return []ui.Field{
		uifield.Text("Project directory", "explicit absolute project context", cwd, func(a *app.Arguments, s string) { a.Cwd = s }),
		uifield.Text("Non-Git project root", "absolute containing root outside Git; empty for Git", root, func(a *app.Arguments, s string) { a.ProjectRoot = s }),
	}
}
