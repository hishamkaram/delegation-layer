package execution

import (
	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uidefaults "github.com/hishamkaram/delegation-layer/internal/tui/ui/defaults"
	uifield "github.com/hishamkaram/delegation-layer/internal/tui/ui/field"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui/reconcile"
)

func Action(root string, run ui.Handler) ui.Action {
	a := uidefaults.Scoped(root, "schedule", "execution")
	return ui.Action{ID: "schedule-execution", Label: "Inspect execution", Arguments: a, Kind: session.Read, Fields: []ui.Field{uifield.Text("Task ID", "scheduled occurrence task ID", "", func(a *app.Arguments, s string) { a.TaskID = s })}, Run: run, Reconciliation: func(a app.Arguments) []string { return reconcile.Scoped(a, "schedule", "execution", a.TaskID) }}
}
