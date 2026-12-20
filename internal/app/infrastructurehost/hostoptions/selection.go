package hostoptions

import (
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
)

// Supervisor composes previously validated accepted data.
// The journal owns the snapshots; these options own independent environment copies.
// The fixed entry validates native custody and context before calling this helper
// and separately supplies its private daemon-start grant afterward.
func Supervisor(artifacts infrastartup.Artifacts, launch infralaunch.LaunchContext, callbacks Callbacks) pueue.Options {
	return callbacks.ApplyTo(pueue.Options{
		RuntimeClientExecutable:       launch.SupervisorExecutable,
		ControlOwnerExecutable:        artifacts.Runner,
		PrivateTerminalEventRunner:    artifacts.Runner,
		Environment:                   slices.Clone(launch.ControlEnvironment),
		PrivateMaintenanceEnvironment: slices.Clone(launch.MaintenanceEnvironment),
	})
}
