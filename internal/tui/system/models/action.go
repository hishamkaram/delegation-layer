package models

import (
	"context"
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/modeldiscovery"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uifield "github.com/hishamkaram/delegation-layer/internal/tui/ui/field"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui/reconcile"
	uiresult "github.com/hishamkaram/delegation-layer/internal/tui/ui/result"
)

type Backend interface {
	Models(app.Arguments) (modeldiscovery.Response, app.OperationResult)
}

func New(backend Backend, request app.Arguments) ui.Action {
	return ui.Action{ID: "models", Label: "Discover models", Description: "Explicit advisory discovery may check/launch the selected provider; it does not create a task.", Arguments: request, Kind: session.Effect, Confirm: true, Fields: []ui.Field{uifield.Text("Working directory", "absolute discovery context; blank uses the current directory", request.Cwd, func(a *app.Arguments, s string) { a.Cwd = s })}, Reconciliation: func(a app.Arguments) []string {
		return reconcile.Scoped(a, "doctor", "--provider", a.Provider, "--cwd", a.Cwd)
	}, Run: func(_ context.Context, a app.Arguments) ui.Feedback {
		response, result := backend.Models(a)
		feedback := uiresult.Describe(result)
		var text strings.Builder
		fmt.Fprintf(&text, "Provider: %s\nStatus: %s\nObserved: %s\nComplete: %t\nReason: %s\n", response.Provider, response.Status, response.ObservedAt, response.Complete, response.ReasonCode)
		for _, model := range response.Models {
			fmt.Fprintf(&text, "\n%s %s\n  Effort: %s", model.ID, model.Name, strings.Join(model.Efforts, ", "))
		}
		feedback.Title = "Models"
		if response.Failure != nil {
			fmt.Fprintf(&text, "\nFailure: %s\nNext: %s\n", response.Failure.Code, response.Failure.NextAction)
		}
		feedback.Body = text.String() + "\n" + feedback.Body
		return feedback
	}}
}
