// Package system presents explicit discovery and infrastructure controls. It
// owns no installation, provider configuration, task or resource authority.
package system

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/app"
	"github.com/hishamkaram/delegation-layer/internal/tui/system/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/tui/system/devices"
	"github.com/hishamkaram/delegation-layer/internal/tui/system/doctor"
	"github.com/hishamkaram/delegation-layer/internal/tui/system/providers"
	"github.com/hishamkaram/delegation-layer/internal/tui/system/remote"
	"github.com/hishamkaram/delegation-layer/internal/tui/system/schedulercontrol"
	"github.com/hishamkaram/delegation-layer/internal/tui/system/supervisorcontrol"
	"github.com/hishamkaram/delegation-layer/internal/tui/system/workspace"
	"github.com/hishamkaram/delegation-layer/internal/tui/ui"
)

type Backend interface {
	providers.Backend
	supervisorcontrol.Backend
	schedulercontrol.Backend
	devices.Backend
	workspace.Backend
	checkpoint.Backend
	remote.Backend
}

func NewSection(backend Backend, base app.Arguments, cwd string) ui.Section {
	actions := supervisorcontrol.Actions(backend, base.Root)
	actions = append(actions, schedulercontrol.Actions(backend, base.Root)...)
	actions = append(actions, doctor.Installation(backend, base.Root)...)
	actions = append(actions, devices.Actions(backend, base.Root)...)
	actions = append(actions, workspace.Actions(backend, base)...)
	actions = append(actions, checkpoint.Actions(backend, base, cwd)...)
	actions = append(actions, remote.Actions(backend, base)...)
	return ui.Section{Name: "System", Load: func(_ context.Context, page ui.PageRequest) (ui.Page, error) {
		return providers.Load(backend, base.Root, cwd, page)
	}, Actions: actions}
}
