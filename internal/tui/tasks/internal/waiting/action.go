package waiting

import (
	"context"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	taskfeedback "github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/feedback"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/scope"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/taskfield"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

type Backend interface {
	Wait(context.Context, app.Arguments) app.OperationResult
}

func New(backend Backend, base app.Arguments) ui.Action {
	a := scope.Defaults(base, "wait")
	return ui.Action{
		ID: "task-wait", Label: "Wait for task results", Description: "Finite passive any/all wait over up to32 unique local tasks. Undetermined liveness alone is not terminal evidence.", Arguments: a, Kind: session.Read,
		Fields: []ui.Field{
			{Label: "Task IDs", Hint: "one local ID per line or space; maximum32", Multiline: true, Apply: func(a *app.Arguments, s string) error { a.WaitTaskIDs = strings.Fields(s); return nil }},
			taskfield.Boolean("Wait for all", "false returns when any task has terminal evidence", false, func(a *app.Arguments, b bool) { a.WaitAll = b }),
			taskfield.Duration("Watch", a.Watch, func(a *app.Arguments, d time.Duration) { a.Watch = d }),
		}, Reconciliation: func(a app.Arguments) []string {
			result := []string{"delegate", "--root", a.Root, "wait", "--watch", "0s", "--json"}
			return append(result, a.WaitTaskIDs...)
		}, Run: func(ctx context.Context, a app.Arguments) ui.Feedback {
			return taskfeedback.Describe(backend.Wait(ctx, a))
		},
	}
}
