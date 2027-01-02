package dispatch

import (
	"context"
	"fmt"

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
	PreviewDispatch(context.Context, app.Arguments) (app.DispatchPreview, error)
	Dispatch(context.Context, app.Arguments) app.OperationResult
}

func New(backend Backend, base app.Arguments, cwd string, remote bool) ui.Action {
	a := scope.Defaults(base, "dispatch")
	fields := []ui.Field{uifield.Text("Provider", "exact installed provider; local auto/Team may leave blank", a.Provider, func(a *app.Arguments, s string) { a.Provider = s })}
	label, blankMode := "Dispatch local task", "blank keeps the provider's default"
	var optional []ui.Field
	if remote {
		label, blankMode = "Dispatch remote task", "blank is false on a remote device"
		fields = append(fields, remoteTargetFields()...)
		optional = remoteAdvancedFields(base.SSHConfig)
	} else {
		fields = append(fields, uifield.Text("Working directory", "absolute; leave empty when attaching an existing managed workspace", cwd, func(a *app.Arguments, s string) { a.Cwd = s }))
		optional = append(optional,
			taskfield.Boolean("Auto provider", "true or false; mutually exclusive with explicit provider", a.Auto, func(a *app.Arguments, b bool) { a.Auto = b }),
			uifield.Text("Isolation", "optional git-worktree", a.Isolation, func(a *app.Arguments, s string) { a.Isolation = s }),
			uifield.Text("Workspace ID", "attach to an existing managed workspace", a.WorkspaceID, func(a *app.Arguments, s string) { a.WorkspaceID = s }),
			uifield.Text("Base revision", "optional managed worktree base", a.Base, func(a *app.Arguments, s string) { a.Base = s }),
			uifield.Text("Workspace helper budget", "optional finite helper budget", a.WorkspaceBudget, func(a *app.Arguments, s string) { a.WorkspaceBudget = s }))
		optional = append(optional, teamFields()...)
	}
	fields = append(fields, taskfield.Brief()...)
	fields = append(fields, executionFields(a, blankMode)...)
	fields = append(fields, taskfield.Advanced(optional...)...)
	return ui.Action{
		ID: label, Label: label, Description: "Submit exactly one request. Review destination, provider, requested options and permission intent. An uncertain admission is inspected, never automatically retried.",
		Arguments: a, Fields: fields, Kind: session.Effect, Confirm: true, Capture: captureTaskID,
		Preview: func(ctx context.Context, a app.Arguments) (ui.Preview, error) { return preview(backend, ctx, a) },
		Reconciliation: func(a app.Arguments) []string {
			handle := a.TaskID
			if remote {
				handle = "remote:" + handle
			}
			return readback.Command(a, "status", handle)
		}, Run: func(ctx context.Context, a app.Arguments) ui.Feedback {
			return taskfeedback.Describe(backend.Dispatch(ctx, a))
		},
	}
}

func captureTaskID(a *app.Arguments) error {
	id, err := randomid.NewTaskID()
	if err == nil {
		a.TaskID = id
	}
	return err
}

func preview(backend Backend, ctx context.Context, a app.Arguments) (ui.Preview, error) {
	resolved, err := backend.PreviewDispatch(ctx, a)
	if err != nil {
		return ui.Preview{}, err
	}
	provider := resolved.Provider
	if resolved.Auto {
		provider = "automatic selection by the existing admission owner"
	}
	mode := string(resolved.InteractionMode)
	if mode == "" {
		mode = "default of the provider that is picked"
	}
	summary := fmt.Sprintf("Resolved request\nProvider: %s\nModel: %s\nEffort: %s\nPermission: %s\nInteraction mode: %s\nBudget: %s\nOutput silence timeout: %s\nBlank model/effort values retain the provider default; no value is invented.",
		provider, resolved.Config.Model, resolved.Config.Effort, resolved.Config.Permission, mode, resolved.Config.Budget, resolved.Config.OutputSilenceTimeout)
	if resolved.Team != nil {
		summary += fmt.Sprintf("\nTeam/member: %s/%s\nTeam revision: %d\nThis selected catalog/revision is pinned; drift requires a new review.",
			resolved.Team.Target.Team.TeamID, resolved.Team.Target.MemberID, resolved.Team.TeamRevision)
	}
	return ui.Preview{Arguments: resolved.Arguments, Summary: summary}, nil
}

func remoteTargetFields() []ui.Field {
	return []ui.Field{
		uifield.Text("SSH device", "existing SSH configuration alias; no automatic trust", "", func(a *app.Arguments, s string) { a.Device = s }),
		uifield.Text("Destination root", "absolute destination state root", "", func(a *app.Arguments, s string) { a.RemoteRoot = s }),
		uifield.Text("Destination working directory", "absolute; or choose an input manifest", "", func(a *app.Arguments, s string) { a.RemoteCwd = s }),
	}
}

func remoteAdvancedFields(sshConfig string) []ui.Field {
	return []ui.Field{
		uifield.Text("SSH configuration", "optional existing user-owned config", sshConfig, func(a *app.Arguments, s string) { a.SSHConfig = s }),
		uifield.Text("Destination executable", "installed Delegate executable; launched in place", "delegate", func(a *app.Arguments, s string) { a.RemoteExecutable = s }),
		uifield.Text("Input manifest", "optional existing input selection manifest", "", func(a *app.Arguments, s string) { a.InputManifest = s }),
		uifield.Text("Output manifest", "optional existing output selection manifest", "", func(a *app.Arguments, s string) { a.OutputManifest = s }),
	}
}

func executionFields(defaults app.Arguments, blankMode string) []ui.Field {
	primary := []ui.Field{
		uifield.Text("Permission", "native permission intent, not an independent sandbox", defaults.Config.Permission, func(a *app.Arguments, s string) { a.Config.Permission = s }),
		uifield.Text("Budget", "required: positive duration or unlimited", defaults.Config.Budget, func(a *app.Arguments, s string) { a.Config.Budget = s }),
	}
	primary = append(primary, taskfield.Advanced(
		uifield.Text("Requested model", "exact native ID; discovery is advisory", defaults.Config.Model, func(a *app.Arguments, s string) { a.Config.Model = s }),
		uifield.Text("Effort", "exact requested effort; blank keeps owner default", defaults.Config.Effort, func(a *app.Arguments, s string) { a.Config.Effort = s }),
		uifield.Text("Output silence timeout", "opt-in; blank keeps default disabled", defaults.Config.OutputSilenceTimeout, func(a *app.Arguments, s string) { a.Config.OutputSilenceTimeout = s }),
		uifield.Text("Native timeout", "optional provider-native timeout", defaults.Config.NativeTimeout, func(a *app.Arguments, s string) { a.Config.NativeTimeout = s }),
		taskfield.OptionalBoolean("Interactive", "true lets the provider ask and take guidance, false does not; "+blankMode, func(a *app.Arguments, b bool) {
			a.Config.Interactive, a.InteractionOmitted = b, false
		}),
		uifield.Text("Review target", "optional uncommitted, base:BRANCH or commit:SHA", defaults.ReviewTarget, func(a *app.Arguments, s string) { a.ReviewTarget = s }),
	)...)
	return append(primary, taskfield.Advanced(taskfield.ResourceGuards(defaults)...)...)
}

func teamFields() []ui.Field {
	return []ui.Field{
		uifield.Text("Team scope", "optional user or project; requires explicit Team/member", "", func(a *app.Arguments, s string) { a.TeamScope = s }),
		uifield.Text("Team ID", "explicit optional Team", "", func(a *app.Arguments, s string) { a.TeamID = s }),
		uifield.Text("Member ID", "explicit optional Member", "", func(a *app.Arguments, s string) { a.MemberID = s }),
		uifield.Text("Non-Git project root", "optional absolute project identity", "", func(a *app.Arguments, s string) { a.ProjectRoot = s }),
	}
}
