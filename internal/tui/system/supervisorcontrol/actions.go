package supervisorcontrol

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
	Supervisor(app.Arguments) app.OperationResult
}

func Actions(backend Backend, root string) []ui.Action {
	var actions []ui.Action
	for _, operation := range []string{"status", "migrate", "ensure-owner", "stop-owner"} {
		a := uidefaults.Scoped(root, "supervisor", operation)
		description := "Explicit supervisor operation; existing active-work and custody guards remain authoritative."
		if operation == "ensure-owner" {
			description = "Requires a prepared persistent user context outside any task-owned lifetime."
		}
		actions = append(actions, ui.Action{ID: "supervisor-" + operation, Label: "Supervisor: " + operation, Description: description, Arguments: a, Kind: session.Effect, Confirm: operation != "status", Reconciliation: func(a app.Arguments) []string { return reconcile.Scoped(a, "supervisor", "status") }, Run: func(_ context.Context, a app.Arguments) ui.Feedback {
			return infrastructure.Describe(backend.Supervisor(a))
		}})
	}
	return actions
}
