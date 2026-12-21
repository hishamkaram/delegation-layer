package schedulecommand

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/schedules/internal/schedulefeedback"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui/reconcile"
)

type Backend interface {
	Schedules(context.Context, app.Arguments) app.OperationResult
	ScheduleMutation(app.Arguments) app.OperationResult
}

func Handler(backend Backend) ui.Handler {
	return func(ctx context.Context, a app.Arguments) ui.Feedback {
		var result app.OperationResult
		if scheduleMutation(a) {
			result = backend.ScheduleMutation(a)
		} else {
			result = backend.Schedules(ctx, a)
		}
		return schedulefeedback.Describe(a, result)
	}
}

func Readback(a app.Arguments) []string {
	return reconcile.Scoped(a, "schedule", "show", a.ScheduleID)
}

func scheduleMutation(a app.Arguments) bool {
	switch a.ScheduleAction {
	case "create", "pause", "resume", "delete":
		return true
	case "policy":
		return a.SchedulePolicyOperation == "set"
	default:
		return false
	}
}
