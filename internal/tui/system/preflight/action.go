package preflight

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uifield "github.com/hishamkaram/delegation-layer/internal/tui/ui/field"
	uiresult "github.com/hishamkaram/delegation-layer/internal/tui/ui/result"
)

type Backend interface {
	Preflight(context.Context, app.Arguments) app.OperationResult
}

func New(backend Backend, request app.Arguments) ui.Action {
	return ui.Action{ID: "preflight", Label: "Explicit preflight", Description: "This can launch a provider check, but creates no task. Preserve the exact requested provider/model/permissions.", Arguments: request, Kind: session.Effect, Confirm: true, Fields: preflightFields(request.Cwd), Run: func(ctx context.Context, a app.Arguments) ui.Feedback {
		return uiresult.Describe(backend.Preflight(ctx, a))
	}}
}

func preflightFields(cwd string) []ui.Field {
	return []ui.Field{
		uifield.Text("Working directory", "absolute provider workspace", cwd, func(a *app.Arguments, s string) { a.Cwd = s }),
		uifield.Text("Permission", "native permission intent", "read-only", func(a *app.Arguments, s string) { a.Config.Permission = s }),
		uifield.Text("Model", "exact model; blank keeps provider default", "", func(a *app.Arguments, s string) { a.Config.Model = s }),
		uifield.Text("Effort", "exact effort; blank keeps default", "", func(a *app.Arguments, s string) { a.Config.Effort = s }),
		uifield.Text("Budget", "required: positive duration or unlimited", "", func(a *app.Arguments, s string) { a.Config.Budget = s }),
		uifield.Text("Native timeout", "optional provider-native timeout", "", func(a *app.Arguments, s string) { a.Config.NativeTimeout = s }),
		uifield.Text("Review target", "optional uncommitted, base:BRANCH or commit:SHA", "", func(a *app.Arguments, s string) { a.ReviewTarget = s }),
	}
}
