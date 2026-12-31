// Package tasks presents task history and explicit lifecycle actions. It owns
// view/form values only; task lifecycle and history remain their own owners.
package tasks

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/history"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/content"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/continuation"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/control"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/dispatch"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/interaction"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/taskpage"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/taskrow"
	"github.com/hishamkaram/delegation-layer/internal/tui/tasks/internal/waiting"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

type Backend interface {
	dispatch.Backend
	continuation.Backend
	interaction.Backend
	waiting.Backend
	control.Backend
	content.Backend
}

type views struct {
	backend Backend
	base    app.Arguments
	cwd     string
}

func NewSection(backend Backend, base app.Arguments, cwd string, catalog *history.Catalog) ui.Section {
	v := views{backend: backend, base: base, cwd: cwd}
	return ui.Section{Name: "Tasks", Load: func(ctx context.Context, request ui.PageRequest) (ui.Page, error) {
		return taskpage.Load(ctx, request, catalog, v.entry)
	}, Actions: v.globalActions()}
}

func (v views) entry(row history.Row) ui.Entry {
	entry := taskrow.Entry(row)
	if !isRemote(row.Handle()) {
		entry.Conversation = row.Handle()
	}
	entry.Actions = v.taskActions(row.Handle())
	return entry
}
