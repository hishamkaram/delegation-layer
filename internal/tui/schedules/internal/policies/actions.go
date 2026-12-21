package policies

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
	get := uidefaults.Scoped(root, "schedule", "policy", "get")
	get.ScheduleID = id
	set := uidefaults.Scoped(root, "schedule", "policy", "set")
	set.ScheduleID = id
	result = append(result, ui.Action{ID: "schedule-policy-get", Label: "Quota policy", Arguments: get, Kind: session.Read, Run: run, Reconciliation: schedulecommand.Readback},
		ui.Action{ID: "schedule-policy-set", Label: "Set quota policy", Arguments: set, Kind: session.Effect, Confirm: true, Description: "Change explicit admission-hold policy, not the immutable schedule definition.", Run: run, Reconciliation: schedulecommand.Readback, Fields: []ui.Field{
			uifield.Text("Quota hold", "on or off; blank preserves current value", "", func(a *app.Arguments, s string) { a.ScheduleQuotaHold = s }),
			uifield.Text("Maximum hold", "duration; blank preserves current value", "", func(a *app.Arguments, s string) { a.ScheduleQuotaMaxHold = s }),
		}})
	return result
}
