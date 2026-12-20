package lifecycle

import (
	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/schedules/internal/schedulecommand"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uidefaults "github.com/hishamkaram/delegation-layer/internal/tui/ui/defaults"
	uifield "github.com/hishamkaram/delegation-layer/internal/tui/ui/field"
)

func Actions(root, id string, run ui.Handler) []ui.Action {
	var result []ui.Action
	for _, action := range []string{"show", "health", "history", "pause", "resume", "delete"} {
		a := uidefaults.Scoped(root, "schedule", action)
		a.ScheduleID = id
		item := ui.Action{ID: "schedule-" + action, Label: action, Arguments: a, Kind: session.Read, Run: run, Reconciliation: schedulecommand.Readback}
		if action == "pause" || action == "resume" || action == "delete" {
			item.Kind = session.Effect
			item.Confirm = true
			item.Description = "Changes future admissions only; active tasks remain supervised. Resume also clears an active quota hold."
		}
		if action == "history" {
			item.Fields = []ui.Field{uifield.Text("Before", "optional RFC3339Nano exclusive cursor", "", func(a *app.Arguments, s string) { a.ScheduleBefore = s })}
		}
		result = append(result, item)
	}
	return result
}
