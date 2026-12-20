package projectdefault

import (
	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/teams/internal/project"
	"github.com/hishamkaram/delegation-layer/internal/tui/teams/internal/teamreadback"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uidefaults "github.com/hishamkaram/delegation-layer/internal/tui/ui/defaults"
	uifield "github.com/hishamkaram/delegation-layer/internal/tui/ui/field"
)

func Action(root string, run ui.Handler, operation string, selected project.Snapshot) ui.Action {
	a := uidefaults.Scoped(root, "teams", "default", operation)
	a.Cwd, a.ProjectRoot = selected.Cwd, selected.Root
	fields := project.Fields(selected.Cwd, selected.Root)
	kind := session.Read
	switch operation {
	case "set":
		kind = session.Effect
		fields = append(fields, uifield.Text("Team scope", "user or project", "user", func(a *app.Arguments, s string) { a.TeamScope = s }), uifield.Text("Team ID", "existing Team ID", "", func(a *app.Arguments, s string) { a.TeamID = s }))
	case "clear":
		kind = session.Effect
	}
	return ui.Action{ID: "team-default-" + operation, Label: "Project default: " + operation, Description: "Defaults guide explicit selection; they do not automatically route tasks.", Fields: fields, Arguments: a, Kind: kind, Confirm: kind == session.Effect, Run: run, Reconciliation: teamreadback.Command}
}
