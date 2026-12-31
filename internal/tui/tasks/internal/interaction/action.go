package interaction

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/author"
	"github.com/hishamkaram/delegation-layer/internal/task/interaction/dismissal"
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
	Reply(context.Context, app.Arguments) app.OperationResult
	Steer(context.Context, app.Arguments) app.OperationResult
}

func captureMessageID(a *app.Arguments) error {
	id, err := randomid.NewTaskID()
	if err == nil {
		a.MessageID = id
	}
	return err
}

func authorField() ui.Field {
	return uifield.Text("Author", "label naming who wrote this; not proof of identity", author.TUI, func(a *app.Arguments, label string) {
		if label == "" {
			label = author.TUI
		}
		a.Author = label
	})
}

func Reply(backend Backend, base app.Arguments, id string) ui.Action {
	a := scope.Defaults(base, "reply")
	a.TaskID = id
	return taskfield.ExactID(ui.Action{
		ID: "task-reply", Label: "Reply to clarification", Description: "Answer a pending native request with an idempotent message. The task owner checks capability and request identity.", Arguments: a, Kind: session.Effect, Confirm: true, Capture: captureMessageID,
		Fields: []ui.Field{
			uifield.Text("Request ID", "copy the exact pending request from Inspect/events", "", func(a *app.Arguments, s string) { a.RequestID = s }),
			uifield.Text("Answers file", "choose a file or inline answers JSON", "", func(a *app.Arguments, s string) { a.Answers = s }),
			{Label: "Answers JSON", Hint: `JSON object keyed by question ID, e.g. {"color":["Blue"]}; choose JSON or a file; leave out an optional question to skip it`, Multiline: true, Apply: func(a *app.Arguments, s string) error {
				if s != "" {
					a.AnswersBytes = []byte(s)
				}
				return nil
			}},
			{Label: "Instead of answering", Hint: "empty, or decline or cancel for a dismissible request; the provider may then end its turn", Apply: func(a *app.Arguments, s string) error {
				if s != "" && s != dismissal.Decline && s != dismissal.Cancel {
					return dismissal.ErrInvalid
				}
				a.Dismissal = s
				return nil
			}},
			authorField(),
		}, Reconciliation: func(a app.Arguments) []string { return readback.Command(a, "events", a.TaskID) },
		Run: func(ctx context.Context, a app.Arguments) ui.Feedback {
			return taskfeedback.Describe(backend.Reply(ctx, a))
		},
	}, id)
}

func Steer(backend Backend, base app.Arguments, id string) ui.Action {
	a := scope.Defaults(base, "steer")
	a.TaskID = id
	return taskfield.ExactID(ui.Action{
		ID: "task-steer", Label: "Steer active turn", Description: "Send guidance only where the recorded active provider supports steering. No provider substitution.", Arguments: a, Fields: append(taskfield.Brief(), authorField()), Kind: session.Effect, Confirm: true, Capture: captureMessageID,
		Reconciliation: func(a app.Arguments) []string { return readback.Command(a, "events", a.TaskID) },
		Run: func(ctx context.Context, a app.Arguments) ui.Feedback {
			return taskfeedback.Describe(backend.Steer(ctx, a))
		},
	}, id)
}
