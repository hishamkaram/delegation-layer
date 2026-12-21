package continuation

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	taskfeedback "github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/feedback"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/readback"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/scope"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/taskfield"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uifield "github.com/hishamkaram/delegation-layer/internal/tui/ui/field"
)

type Backend interface {
	Continue(context.Context, app.Arguments) app.OperationResult
}

func New(backend Backend, base app.Arguments, id string) ui.Action {
	a := scope.Defaults(base, "continue")
	a.TaskID = id
	fields := []ui.Field{uifield.Text("Predecessor task", "exact local predecessor; permission/session/workspace are inherited", id, func(a *app.Arguments, s string) { a.TaskID = s })}
	fields = append(fields, taskfield.Brief()...)
	fields = append(fields, uifield.Text("Budget", "required: positive duration or unlimited", a.Config.Budget, func(a *app.Arguments, s string) { a.Config.Budget = s }))
	fields = append(fields, taskfield.Advanced(
		uifield.Text("Requested model", "optional supported continuation override", a.Config.Model, func(a *app.Arguments, s string) { a.Config.Model = s }),
		uifield.Text("Effort", "optional supported continuation override", a.Config.Effort, func(a *app.Arguments, s string) { a.Config.Effort = s }))...)
	fields = append(fields, taskfield.Advanced(taskfield.ResourceGuards(a)...)...)

	return ui.Action{
		ID: "task-continue", Label: "Continue local task", Description: "Continue only through the recorded exact session and current lifecycle eligibility. Permission is inherited; no fallback or retry.", Arguments: a, Fields: fields, Kind: session.Effect, Confirm: true,
		Capture: func(a *app.Arguments) error {
			id, err := randomid.NewTaskID()
			if err == nil {
				a.SuccessorTaskID = id
			}
			return err
		}, Reconciliation: func(a app.Arguments) []string { return readback.Command(a, "status", a.SuccessorTaskID) },
		Run: func(ctx context.Context, a app.Arguments) ui.Feedback {
			return taskfeedback.Describe(backend.Continue(ctx, a))
		},
	}
}
