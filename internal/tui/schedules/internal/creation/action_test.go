package creation_test

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/task/recordid"
	"github.com/hishamkaram/delegation-layer/internal/tui/internal/formfixture"
	"github.com/hishamkaram/delegation-layer/internal/tui/schedules"
	"github.com/hishamkaram/delegation-layer/internal/tui/schedules/internal/schedulefixture"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func TestScheduleFormPreservesRequestAndOwnsHookCopy(t *testing.T) {
	probe := &schedulefixture.Backend{}
	action := schedules.NewSection(probe, app.Arguments{Values: commandinput.Values{Root: "/state"}}, "/project").Actions[0]
	values := scheduleValues(action.Fields)
	a, err := action.Prepare(values)
	if err != nil {
		t.Fatal(err)
	}
	if err = recordid.ValidateTaskID(a.ScheduleID); err != nil {
		t.Fatal(err)
	}
	if a.Root != "/state" || a.Provider != "claude:print" || a.Config.Model != "requested-model" || a.Config.Permission != "workspace-write" || string(a.BriefBytes) != "exact brief" || !a.ScheduleTimezoneSet {
		t.Fatalf("request changed: %+v", a)
	}
	if action.Arguments.ScheduleHook.Executable != "" {
		t.Fatal("form mutated shared registration defaults")
	}
	second, err := action.Prepare(formfixture.Defaults(action.Fields))
	if err != nil {
		t.Fatal(err)
	}
	if second.ScheduleHook == a.ScheduleHook || a.ScheduleHook.Executable != "/installed/hook" {
		t.Fatal("prepared requests share mutable hook state")
	}
	action.Run(t.Context(), a)
	if probe.Mutations != 1 || probe.Reads != 0 {
		t.Fatal("create did not use mutation owner exclusively")
	}
}

func scheduleValues(fields []ui.Field) []string {
	values := formfixture.Defaults(fields)
	for i, field := range fields {
		switch field.Label {
		case "Cron":
			values[i] = "0 */2 * * *"
		case "Provider":
			values[i] = "claude:print"
		case "Brief text":
			values[i] = "exact brief"
		case "Timezone":
			values[i] = "Asia/Bangkok"
		case "Model":
			values[i] = "requested-model"
		case "Permission":
			values[i] = "workspace-write"
		case "Failure hook":
			values[i] = "/installed/hook"
		}
	}
	return values
}
