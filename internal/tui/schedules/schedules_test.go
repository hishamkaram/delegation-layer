package schedules

import (
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/app/scheduleview"
	"github.com/hishamkaram/delegation-layer/internal/tui/schedules/internal/schedulefixture"
	"github.com/hishamkaram/delegation-layer/internal/tui/session"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func TestScheduleReadsStaySeparateFromMutations(t *testing.T) {
	rows := []scheduleview.ListRow{{ID: strings.Repeat("a", 32), State: "enabled", Cron: "0 */2 * * *", Timezone: "Asia/Bangkok", CreatedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}}
	probe := &schedulefixture.Backend{Response: app.OperationResult{Response: controlresponse.Envelope{Schedules: &rows, ScheduleCursor: "next"}}}
	section := NewSection(probe, app.Arguments{Values: commandinput.Values{Root: "/state"}}, "/project")
	page, err := section.Load(t.Context(), ui.PageRequest{After: "cursor"})
	if err != nil || len(page.Entries) != 1 || probe.Reads != 1 || probe.Mutations != 0 {
		t.Fatalf("refresh mutated state: %+v %v", page, err)
	}
	if probe.Requested[0].ScheduleAfter != "cursor" {
		t.Fatal("page cursor was lost")
	}
	for _, action := range page.Entries[0].Actions {
		if action.Arguments.ScheduleAction == "pause" {
			if !action.Confirm || action.Kind != session.Effect {
				t.Fatal("pause is not confirmed effect")
			}
			action.Run(t.Context(), action.Arguments)
			if probe.Mutations != 1 {
				t.Fatal("pause bypassed mutation owner")
			}
		}
	}
}
