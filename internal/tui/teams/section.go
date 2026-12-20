// Package teams presents scoped Team configuration through its catalog owner.
package teams

import (
	"context"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/teams/internal/definition"
	"github.com/hishamkaram/delegation-layer/internal/tui/teams/internal/project"
	"github.com/hishamkaram/delegation-layer/internal/tui/teams/internal/projectdefault"
	"github.com/hishamkaram/delegation-layer/internal/tui/teams/internal/teamrun"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uidefaults "github.com/hishamkaram/delegation-layer/internal/tui/ui/defaults"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui/match"
)

func NewSection(backend teamrun.Backend, base app.Arguments, cwd string) ui.Section {
	selectedProject := project.New(cwd)
	run := teamrun.Handler(backend)
	root := base.Root
	load := func(ctx context.Context, page ui.PageRequest) (ui.Page, error) {
		a := uidefaults.Scoped(root, "teams", "list")
		selected := selectedProject.Current()
		a.Cwd, a.ProjectRoot = selected.Cwd, selected.Root
		a.TeamAfter = page.After
		response, err := backend.Teams(ctx, a, nil)
		if err != nil {
			return ui.Page{}, err
		}
		if selectedProject.Current().Version != selected.Version {
			return ui.Page{}, context.Canceled
		}
		result := ui.Page{Next: response.NextCursor, Actions: []ui.Action{selectedProject.Action(backend, root), definition.Register(root, run, selected), projectdefault.Action(root, run, "show", selected), projectdefault.Action(root, run, "set", selected), projectdefault.Action(root, run, "clear", selected)}, Summary: "Optional scoped configuration; search filters this page. Defaults never auto-route tasks."}
		result.Summary += "\nTeam project: " + selected.Cwd
		if selected.Root != "" {
			result.Summary += "\nNon-Git root: " + selected.Root
		}
		if response.Teams == nil {
			return result, nil
		}
		for _, row := range *response.Teams {
			if !match.Fields(page.Search, row.Reference.TeamID, row.Name, row.Purpose, row.Reference.Scope) {
				continue
			}
			result.Entries = append(result.Entries, ui.Entry{
				ID: row.Reference.Scope + ":" + row.Reference.TeamID, Title: row.Name,
				Subtitle: fmt.Sprintf("%s • revision %d • %d members", row.Reference.Scope, row.Revision, row.MemberCount),
				Detail:   fmt.Sprintf("Team: %s\nScope: %s\nRevision: %d\n%s\n\nProvider readiness is not implied by a Team definition.", row.Reference.TeamID, row.Reference.Scope, row.Revision, row.Purpose),
				Actions:  []ui.Action{definition.ForRow(root, run, "show", row, selected), definition.ForRow(root, run, "update", row, selected), definition.ForRow(root, run, "delete", row, selected)},
			})
		}
		for _, diagnostic := range response.Diagnostics {
			result.Summary += "\n" + diagnostic.Code + ": " + diagnostic.Message
		}
		return result, nil
	}

	return ui.Section{Name: "Teams", Load: load}
}
