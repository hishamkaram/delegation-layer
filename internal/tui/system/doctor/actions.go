package doctor

import (
	"context"
	"fmt"
	"strings"

	"github.com/hishamkaram/delegation-layer/internal/app"
	doctorreport "github.com/hishamkaram/delegation-layer/internal/app/doctor"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uidefaults "github.com/hishamkaram/delegation-layer/internal/tui/ui/defaults"
	uifield "github.com/hishamkaram/delegation-layer/internal/tui/ui/field"
)

type Backend interface {
	Doctor(app.Arguments) (doctorreport.Report, int)
}

func Installation(backend Backend, root string) []ui.Action {
	a := uidefaults.Scoped(root, "doctor")
	return []ui.Action{{ID: "doctor", Label: "Installation doctor", Description: "Read installation and static readiness; this does not launch a provider.", Arguments: a, Kind: session.Effect, Run: func(_ context.Context, a app.Arguments) ui.Feedback { return run(backend, a) }}}
}

func Provider(backend Backend, request app.Arguments) ui.Action {
	return ui.Action{ID: "provider-doctor", Label: "Provider doctor", Description: "Inspect installation and static readiness for this exact provider/context without a provider turn.", Arguments: request, Kind: session.Effect, Fields: doctorFields(request.Cwd), Run: func(_ context.Context, a app.Arguments) ui.Feedback { return run(backend, a) }}
}

func run(backend Backend, a app.Arguments) ui.Feedback {
	report, code := backend.Doctor(a)
	var text strings.Builder
	fmt.Fprintf(&text, "Root: %s (%s)\nInstallation: %s\nCompatibility: %s\nSupervisor: %s; liveness %s; work %s", report.Root.Path, report.Root.Status, report.Installation.Status, report.Installation.Compatibility, report.Supervisor.Binding, report.Supervisor.Liveness, report.Supervisor.ActiveWork)
	for _, issue := range report.AllIssues() {
		fmt.Fprintf(&text, "\n%s (%s): %s", issue.Code, issue.Area, issue.NextStep)
	}
	feedback := ui.Feedback{Title: "Doctor", Body: text.String()}
	if code != 0 {
		feedback.Err = fmt.Errorf("doctor reported issues (exit %d)", code)
	}
	return feedback
}

func doctorFields(cwd string) []ui.Field {
	return []ui.Field{
		uifield.Text("Working directory", "absolute context for this provider", cwd, func(a *app.Arguments, s string) { a.Cwd = s }),
		uifield.Text("Model", "optional requested model", "", func(a *app.Arguments, s string) { a.Config.Model = s }),
		uifield.Text("Effort", "optional requested effort", "", func(a *app.Arguments, s string) { a.Config.Effort = s }),
		uifield.Text("Review target", "optional uncommitted, base:BRANCH or commit:SHA", "", func(a *app.Arguments, s string) { a.ReviewTarget = s }),
	}
}
