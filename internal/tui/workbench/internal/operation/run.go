package operation

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"
	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

type Result struct {
	OperationID uint64
	Epoch       uint64
	Section     int
	Reference   session.Reference
	Key         string
	Feedback    ui.Feedback
}

type Context struct {
	Tracker          *session.Tracker
	Publish          func(tea.Msg)
	Check            func(context.Context) error
	MayStart         func(app.Arguments) error
	Epoch            uint64
	Section          int
	Invalid, Restart bool
}

// Queue owns only the in-flight UI keys. The session tracker keeps the
// actual operation and its completion until the renderer acknowledges it.
type Queue struct{ busy map[string]bool }

func New() Queue { return Queue{busy: make(map[string]bool)} }

func (q *Queue) Complete(key string) { delete(q.busy, key) }

func (q *Queue) Start(owner Context, action ui.Action, request app.Arguments) string {
	kind := action.Kind
	if action.KindFor != nil {
		kind = action.KindFor(request)
	}
	key := fmt.Sprintf("%q", []string{action.ID, request.Root, request.TaskID, request.ResumeTask, request.ScheduleID, request.WorkspaceID, request.CheckpointID, request.TeamScope, request.TeamID, request.ProjectRoot})
	if q.busy[key] {
		return "This operation is already in flight"
	}
	if kind == session.Effect && owner.Invalid {
		return "Source root binding changed; reopen and validate the context before another effect"
	}
	if kind == session.Effect && owner.Restart {
		return "This state root requires restart after unresolved cleanup; new effects are blocked"
	}
	reconcile := action.Reconcile
	if action.Reconciliation != nil {
		reconcile = action.Reconciliation(request)
	}
	reference := session.Reference{Description: actionReference(action.Label, request), Command: reconcile}
	epoch, section := owner.Epoch, owner.Section
	q.busy[key] = true
	var feedback ui.Feedback
	work := func(ctx context.Context) session.Disposition {
		if kind == session.Effect {
			if feedback = owner.refusal(ctx, request); feedback.Err != nil {
				return session.Disposition{Err: feedback.Err}
			}
		}
		feedback = action.Run(ctx, request)
		return session.Disposition{Err: feedback.Err, RestartRequired: feedback.RestartRequired}
	}
	complete := func(id uint64, err error) {
		if err != nil && feedback.Err == nil {
			feedback.Err = err
		}
		owner.Publish(Result{OperationID: id, Epoch: epoch, Section: section, Reference: reference, Key: key, Feedback: feedback})
	}
	var err error
	if kind == session.Effect {
		_, err = owner.Tracker.StartEffect(reference, work, complete)
	} else {
		_, err = owner.Tracker.Start(kind, reference, func(ctx context.Context) error { return work(ctx).Err }, complete)
	}
	if err != nil {
		delete(q.busy, key)
		return err.Error()
	}
	return ""
}

// refusal says why an effect may not run now, if so.
func (c Context) refusal(ctx context.Context, request app.Arguments) ui.Feedback {
	if c.Check != nil {
		if err := c.Check(ctx); err != nil {
			return ui.Feedback{Err: err, Body: err.Error(), ContextInvalid: true}
		}
	}
	if c.MayStart != nil {
		if err := c.MayStart(request); err != nil {
			return ui.Feedback{Err: err, Body: "Not started: " + err.Error()}
		}
	}
	return ui.Feedback{}
}

func actionReference(label string, a app.Arguments) string {
	for _, item := range []struct{ name, value string }{{"task", a.TaskID}, {"successor", a.SuccessorTaskID}, {"message", a.MessageID}, {"schedule", a.ScheduleID}, {"workspace", a.WorkspaceID}, {"checkpoint", a.CheckpointID}, {"team", a.TeamID}, {"scope", a.TeamScope}, {"device", a.Device}} {
		if item.value != "" {
			label += " " + item.name + "=" + item.value
		}
	}
	return label
}
