package creation

import (
	"strconv"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/task/randomid"
	"github.com/hishamkaram/delegation-layer/internal/tui/schedules/internal/schedulecommand"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uidefaults "github.com/hishamkaram/delegation-layer/internal/tui/ui/defaults"
	uifield "github.com/hishamkaram/delegation-layer/internal/tui/ui/field"
)

func Action(root, cwd string, run ui.Handler) ui.Action {
	a := uidefaults.Scoped(root, "schedule", "create")
	fields := []ui.Field{
		uifield.Text("Working directory", "absolute provider workspace", cwd, func(a *app.Arguments, s string) { a.Cwd = s }),
		uifield.Text("Cron", "five fields, e.g. 0 */2 * * *", "", func(a *app.Arguments, s string) { a.ScheduleCron = s }),
		uifield.Text("Timezone", "IANA zone; blank uses the scheduler default", "", func(a *app.Arguments, s string) { a.ScheduleTimezone = s; a.ScheduleTimezoneSet = s != "" }),
		uifield.Text("Provider", "exact provider; leave blank for auto or Team", "", func(a *app.Arguments, s string) { a.Provider = s }),
		{Label: "Auto", Hint: "true or false; mutually exclusive with provider", Value: "false", Apply: func(a *app.Arguments, s string) error {
			value, err := strconv.ParseBool(s)
			if err == nil {
				a.Auto = value
			}
			return err
		}},
		uifield.Text("Brief file", "choose a file or inline text", "", func(a *app.Arguments, s string) { a.Brief = s }),
		{Label: "Brief text", Hint: "choose text or a file", Multiline: true, Apply: func(a *app.Arguments, s string) error {
			if s != "" {
				a.BriefBytes = []byte(s)
			}
			return nil
		}},
	}
	fields = append(fields, scheduleExecutionFields()...)
	fields = append(fields, scheduleHookFields()...)
	return ui.Action{
		ID: "schedule-create", Label: "Create schedule", Arguments: a, Fields: fields, Kind: session.Effect, Confirm: true,
		Description: "Save an immutable recurring definition. This does not start a scheduler host or provider.", Capture: func(a *app.Arguments) error {
			id, err := randomid.NewTaskID()
			if err == nil {
				a.ScheduleID = id
			}
			return err
		},
		Reconciliation: schedulecommand.Readback, Run: run,
	}
}

func scheduleExecutionFields() []ui.Field {
	return []ui.Field{
		uifield.Text("Model", "exact requested model; blank keeps provider/Team default", "", func(a *app.Arguments, s string) { a.Config.Model = s }),
		uifield.Text("Effort", "exact provider-supported effort; blank keeps default", "", func(a *app.Arguments, s string) { a.Config.Effort = s }),
		uifield.Text("Permission", "native permission intent; blank keeps owner default", "", func(a *app.Arguments, s string) { a.Config.Permission = s }),
		uifield.Text("Task budget", "required: positive duration or unlimited", "", func(a *app.Arguments, s string) { a.Config.Budget = s }),
		uifield.Text("Output silence timeout", "opt-in duration; blank disables", "", func(a *app.Arguments, s string) { a.Config.OutputSilenceTimeout = s }),
		uifield.Text("Native timeout", "optional provider-native timeout", "", func(a *app.Arguments, s string) { a.Config.NativeTimeout = s }),
		uifield.Text("Review target", "uncommitted, base:BRANCH or commit:SHA", "", func(a *app.Arguments, s string) { a.ReviewTarget = s }),
		uifield.Text("Team scope", "optional user or project", "", func(a *app.Arguments, s string) { a.TeamScope = s }),
		uifield.Text("Team ID", "explicit Team target", "", func(a *app.Arguments, s string) { a.TeamID = s }),
		uifield.Text("Member ID", "explicit Team member", "", func(a *app.Arguments, s string) { a.MemberID = s }),
		uifield.Text("Non-Git project root", "optional explicit project root", "", func(a *app.Arguments, s string) { a.ProjectRoot = s }),
	}
}

func scheduleHookFields() []ui.Field {
	return []ui.Field{
		uifield.Text("Failure hook", "opt-in absolute installed executable", "", func(a *app.Arguments, s string) {
			hook := uidefaults.Command("schedule", "create").ScheduleHook
			if a.ScheduleHook != nil {
				copy := *a.ScheduleHook
				hook = &copy
			}
			hook.Executable = s
			a.ScheduleHook = hook
		}),
		uifield.Integer("Failure threshold", "", 1, func(a *app.Arguments, n int64) { a.ScheduleHook.Threshold = n }),
		{Label: "Hook timeout", Hint: "positive duration, at most 1m", Value: "10s", Apply: func(a *app.Arguments, s string) error {
			value, err := time.ParseDuration(s)
			if err == nil {
				a.ScheduleHook.Timeout = value
			}
			return err
		}},
	}
}
