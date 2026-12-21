package pageview

import (
	"context"
	"fmt"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
	uidefaults "github.com/hishamkaram/delegation-layer/internal/tui/ui/defaults"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui/match"
)

type Backend interface {
	Schedules(context.Context, app.Arguments) app.OperationResult
}

func Load(ctx context.Context, backend Backend, root string, page ui.PageRequest, actions func(string) []ui.Action) (ui.Page, error) {
	a := uidefaults.Scoped(root, "schedule", "list")
	a.ScheduleAfter = page.After
	response := backend.Schedules(ctx, a)
	if response.Err != nil {
		return ui.Page{}, response.Err
	}
	result := ui.Page{Next: response.Response.ScheduleCursor, Summary: "Immutable definitions; search filters this page. Host readiness is separate from schedule health."}
	if response.Response.Schedules == nil {
		return result, nil
	}
	for _, row := range *response.Response.Schedules {
		if !match.Fields(page.Search, row.ID, string(row.State), row.Cron, row.Timezone) {
			continue
		}
		result.Entries = append(result.Entries, ui.Entry{
			ID: row.ID, Title: row.ID, Subtitle: fmt.Sprintf("%s • %s • %s", row.State, row.Cron, row.Timezone),
			Detail:  fmt.Sprintf("Schedule: %s\nState: %s\nCron: %s\nTimezone: %s\nCreated: %s\n\nPause/delete never cancel an already admitted task.", row.ID, row.State, row.Cron, row.Timezone, row.CreatedAt.Format(time.RFC3339)),
			Actions: actions(row.ID),
		})
	}
	return result, nil
}
