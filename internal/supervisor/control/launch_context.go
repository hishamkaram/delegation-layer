package control

import (
	"github.com/hishamkaram/delegation-layer/internal/pueue/bindingrecord"
	bindingrecovery "github.com/hishamkaram/delegation-layer/internal/supervisor/binding/recovery"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/control/internal/launchcontext"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	installclient "github.com/hishamkaram/delegation-layer/internal/supervisor/installation/client"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// Routed work selects its target's recorded installed client first. This is
// metadata and path selection only; the resident re-reads canonical authority.
func (r ControlRuntime) captureLaunchContext(pin taskdir.RootPin) (infralaunch.LaunchContext, error) {
	saved, found, err := bindingrecord.Read(pin.Root())
	if err != nil {
		return infralaunch.LaunchContext{}, err
	}
	var client string
	if found {
		client, _, err = bindingrecovery.ResolveRecoveryPrivateSupervisorExecutables(pin.Root(), saved, r.Lookup)
	} else {
		client, err = installclient.ResolveInstalledSupervisorClient(r.Lookup)
	}
	if err != nil {
		return infralaunch.LaunchContext{}, err
	}
	return launchcontext.Capture(pin, r.Options, client)
}
