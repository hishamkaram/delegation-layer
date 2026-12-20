package schedulercontrol

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/system/internal/infrastructure"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uidefaults "github.com/hishamkaram/delegation-layer/internal/tui/ui/defaults"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui/reconcile"
)

type Backend interface {
	Scheduler(context.Context, app.Arguments) app.OperationResult
}

func Actions(backend Backend, root string) []ui.Action {
	var actions []ui.Action
	for _, operation := range []string{"status", "stop", "migrate"} {
		a := uidefaults.Scoped(root, "scheduler", operation)
		kind := session.Effect
		if operation == "status" {
			kind = session.Read
		}
		actions = append(actions, ui.Action{ID: "scheduler-" + operation, Label: "Scheduler: " + operation, Description: "Stop does not cancel admitted tasks. Migration requires the host stopped; no automatic recovery or launch.", Arguments: a, Kind: kind, Confirm: operation != "status", Reconciliation: func(a app.Arguments) []string { return reconcile.Scoped(a, "scheduler", "status") }, Run: func(ctx context.Context, a app.Arguments) ui.Feedback {
			return infrastructure.Describe(backend.Scheduler(ctx, a))
		}})
	}
	return actions
}
