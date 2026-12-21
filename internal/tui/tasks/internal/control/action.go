package control

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	taskfeedback "github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/feedback"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/readback"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/scope"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/taskfield"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uifield "github.com/hishamkaram/delegation-layer/internal/tui/ui/field"
)

type Backend interface {
	Inspect(context.Context, app.Arguments) app.OperationResult
	Collect(context.Context, app.Arguments) app.OperationResult
	Cancel(context.Context, app.Arguments) app.OperationResult
	Recheck(app.Arguments) app.OperationResult
	Events(context.Context, app.Arguments) app.OperationResult
	Logs(context.Context, app.Arguments) app.OperationResult
}

func New(backend Backend, base app.Arguments, command, id string) ui.Action {
	a := scope.Defaults(base, command)
	a.TaskID = id
	result := ui.Action{ID: "task-" + command, Label: command, Arguments: a, Kind: session.Read, Reconciliation: func(a app.Arguments) []string { return readback.Command(a, "status", a.TaskID) }}
	switch command {
	case "status":
		result.Label, result.Kind = "Inspect live status", session.Effect
		result.Description = "Explicit status may contact the supervisor/remote and run existing maintenance. Automatic list refresh stays passive."
		result.Run = func(ctx context.Context, a app.Arguments) ui.Feedback {
			return taskfeedback.Describe(backend.Inspect(ctx, a))
		}
	case "collect":
		result.Label, result.Kind = "Collect result", session.Effect
		result.Description = "Explicitly validate/recover publication. Pending and rejected are result states, not automatic retry requests."
		result.Fields = append(result.Fields, taskfield.Duration("Watch", a.Watch, func(a *app.Arguments, d time.Duration) { a.Watch = d }))
		out := uifield.Text("Output directory", "remote collect only; optional explicit download destination", "", func(a *app.Arguments, s string) { a.OutputDirectory = s })
		result.Fields = append(result.Fields, taskfield.Advanced(out)...)
		result.Run = func(ctx context.Context, a app.Arguments) ui.Feedback {
			return taskfeedback.Describe(backend.Collect(ctx, a))
		}
	case "cancel":
		result.Label, result.Kind, result.Confirm = "Cancel task", session.Effect, true
		result.Description = "Request the existing lifecycle owner's stop for exactly this task. Cancellation does not rewrite a committed outcome."
		result.Run = func(ctx context.Context, a app.Arguments) ui.Feedback {
			return taskfeedback.Describe(backend.Cancel(ctx, a))
		}
	case "events":
		result.Label = "Interaction events"
		// Remote observation records/prunes origin evidence. Classification
		// uses the submitted ID too, including the exact-ID form.
		result.KindFor = func(a app.Arguments) session.Kind {
			if strings.HasPrefix(a.TaskID, "remote:") {
				return session.Effect
			}
			return session.Read
		}
		result.Fields = append(result.Fields,
			taskfield.Duration("Watch", a.Watch, func(a *app.Arguments, d time.Duration) { a.Watch = d }),
			ui.Field{Label: "After cursor", Hint: "existing event cursor; 0 starts at the beginning", Value: "0", Apply: func(a *app.Arguments, s string) error {
				value, err := strconv.ParseUint(s, 10, 64)
				if err == nil {
					a.After = value
				}
				return err
			}})
		result.Run = func(ctx context.Context, a app.Arguments) ui.Feedback {
			return taskfeedback.Describe(backend.Events(ctx, a))
		}
	case "logs":
		result.Label = "Log descriptors"
		result.Description = "Validated output descriptors. Provider log content is opened separately and is never indexed."
		result.Run = func(ctx context.Context, a app.Arguments) ui.Feedback {
			return taskfeedback.Describe(backend.Logs(ctx, a))
		}
	case "recheck":
		result.Label, result.Kind = "Recheck publication", session.Effect
		result.Description = "Use only the existing eligible recovery contract; never rerun the provider."
		result.Run = func(_ context.Context, a app.Arguments) ui.Feedback { return taskfeedback.Describe(backend.Recheck(a)) }
	}
	return taskfield.ExactID(result, id)
}
