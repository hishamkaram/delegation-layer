package definition

import (
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/teamcommand"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/teams/internal/project"
	"github.com/hishamkaram/delegation-layer/internal/tui/teams/internal/teamreadback"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uidefaults "github.com/hishamkaram/delegation-layer/internal/tui/ui/defaults"
	uifield "github.com/hishamkaram/delegation-layer/internal/tui/ui/field"
)

func Register(executionRoot string, run ui.Handler, selected project.Snapshot) ui.Action {
	a := uidefaults.Scoped(executionRoot, "teams", "register")
	scope, cwd, root := "user", "", ""
	if selected.Version > 0 {
		scope, cwd, root = "project", selected.Cwd, selected.Root
	}
	return ui.Action{
		ID: "team-register", Label: "Register Team", Description: "Create a scoped Team from a complete definition. This does not check provider readiness.", Arguments: a, Kind: session.Effect, Confirm: true,
		Fields:         append(teamContextFields(scope, cwd, root), definitionFields()...),
		Reconciliation: teamreadback.Command, Run: run,
	}
}

func ForRow(root string, run ui.Handler, action string, row teamcommand.ListRow, selected project.Snapshot) ui.Action {
	a := uidefaults.Scoped(root, "teams", action)
	a.TeamScope = row.Reference.Scope
	a.TeamID = row.Reference.TeamID
	a.TeamExpectedRevision = row.Revision
	if row.Reference.Scope == "project" {
		a.Cwd, a.ProjectRoot = selected.Cwd, selected.Root
	}
	result := ui.Action{ID: "team-" + action, Label: strings.ToUpper(action[:1]) + action[1:] + " Team", Arguments: a, Kind: session.Read, Run: run, Reconciliation: teamreadback.Command}
	if action == "show" {
		return result
	}
	result.Kind = session.Effect
	result.Confirm = true
	result.Description = fmt.Sprintf("%s %s at expected revision %d. A conflict requires reload and review; no overwrite or retry.", action, row.Reference.TeamID, row.Revision)
	if action == "update" {
		result.Fields = definitionFields()
	}
	return result
}

func teamContextFields(scope, cwd, root string) []ui.Field {
	return []ui.Field{
		uifield.Text("Scope", "user or project", scope, func(a *app.Arguments, s string) { a.TeamScope = s }),
		uifield.Text("Project directory", "absolute; required for project scope only", cwd, func(a *app.Arguments, s string) { a.Cwd = s }),
		uifield.Text("Non-Git project root", "absolute; only when explicitly using a non-Git project", root, func(a *app.Arguments, s string) { a.ProjectRoot = s }),
	}
}

func definitionFields() []ui.Field {
	inline := uifield.Text("Definition JSON", "paste a complete Team definition; choose text or a file, not both", "", func(a *app.Arguments, s string) {
		if s != "" {
			a.TeamDefinitionBytes = []byte(s)
		}
	})
	inline.Multiline = true
	return []ui.Field{
		uifield.Text("Definition file", "existing JSON file; leave empty when pasting JSON", "", func(a *app.Arguments, s string) { a.TeamDefinition = s }), inline,
	}
}
