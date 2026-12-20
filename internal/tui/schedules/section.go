// Package schedules presents immutable schedules and scheduler-owned policy.
package schedules

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/schedules/internal/creation"
	"github.com/hishamkaram/delegation-layer/internal/tui/schedules/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/tui/schedules/internal/lifecycle"
	"github.com/hishamkaram/delegation-layer/internal/tui/schedules/internal/pageview"
	"github.com/hishamkaram/delegation-layer/internal/tui/schedules/internal/policies"
	"github.com/hishamkaram/delegation-layer/internal/tui/schedules/internal/schedulecommand"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

func NewSection(backend schedulecommand.Backend, base app.Arguments, cwd string) ui.Section {
	run := schedulecommand.Handler(backend)
	load := func(ctx context.Context, page ui.PageRequest) (ui.Page, error) {
		return pageview.Load(ctx, backend, base.Root, page, func(id string) []ui.Action {
			return append(lifecycle.Actions(base.Root, id, run), policies.Actions(base.Root, id, run)...)
		})
	}
	return ui.Section{Name: "Schedules", Load: load, Actions: []ui.Action{creation.Action(base.Root, cwd, run), execution.Action(base.Root, run)}}
}
