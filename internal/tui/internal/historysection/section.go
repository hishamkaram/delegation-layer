package historysection

import (
	"context"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/browse"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func New(backend *app.Workbench, a app.Arguments, cwd string, source *browse.Session) ui.Section {
	section := tasks.NewSection(backend, a, cwd, nil)
	section.Load = func(ctx context.Context, request ui.PageRequest) (ui.Page, error) {
		c, cacheErr := source.Catalog()
		page, err := tasks.NewSection(backend, a, cwd, c).Load(ctx, request)
		Notices(&page, cacheErr, source.Description())
		if c == nil && cacheErr == nil {
			page.Summary = "Opening the task history. You can already act on a task by its ID."
		}
		return page, err
	}
	section.Actions = append(section.Actions,
		ui.Action{ID: "history-refresh", Label: "Refresh task discovery", Kind: session.Read, Arguments: a, Run: func(context.Context, app.Arguments) ui.Feedback {
			source.RequestRefresh()
			return ui.Feedback{Body: "History discovery refresh requested; source tasks are unchanged."}
		}},
		ui.Action{ID: "history-rebuild", Label: "Rebuild disposable history cache", Kind: session.Effect, Confirm: true, Arguments: a, Description: "Rebuild derived metadata only. Another open TUI may defer this; task records are never removed.", Run: func(ctx context.Context, _ app.Arguments) ui.Feedback {
			err := source.Rebuild(ctx)
			return ui.Feedback{Body: "History cache rebuild requested", Err: err}
		}},
	)
	return section
}

// Notices projects session-owned availability/provenance without changing
// the adapter's coverage semantics or its rows.
func Notices(page *ui.Page, cacheErr error, description string) {
	var notices []string
	if description != "" {
		notices = append(notices, description)
	}
	if cacheErr != nil {
		notices = append(notices, "History unavailable: "+cacheErr.Error())
	}
	if len(notices) == 0 {
		return
	}
	notice := strings.Join(notices, "\n")
	if len(page.Columns) > 0 {
		page.Strip = strings.Join(strings.Fields(notice), " ") + " · " + page.Strip
		page.Coverage = notice + "\n" + page.Coverage
		return
	}
	page.Summary = notice + "\n" + page.Summary
}
