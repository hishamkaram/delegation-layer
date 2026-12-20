package installation

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/nativeupgrade/preparation"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/profileselection"

	gatewayreply "github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/managerstate"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/profilelock"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"
)

// Installation owns quiescence, profile lock and restart ordering.
type Installation struct {
	Profile string
	Native  preparation.Preparation
}

func (c Installation) Run(ctx context.Context, local deviceclient.LocalContextInfo, executable string, response gatewayreply.Response) (gatewayreply.Response, error) {
	response.Upgrade.Phase = "quiesce_connector"
	manager, err := c.Native.Dependencies.ServiceSelection(c.Profile).Open(local.DelegateExecutable)
	if err != nil {
		return response, err
	}
	stopped, err := manager.Uninstall(ctx)
	response.Service = &stopped
	if err != nil {
		return response, err
	}
	response.Upgrade.Phase = "migrate_installation"
	err = profilelock.WithProfileLock(ctx, c.Profile, func() error {
		return c.applyUpgrade(ctx, local, executable, response.Upgrade, &response)
	})
	if err != nil {
		return response, err
	}
	response.Upgrade.Phase = "restart_connector"
	selectedManager, err := c.Native.Dependencies.ServiceSelection(c.Profile).Open(executable)
	if err != nil {
		return response, err
	}
	response.Upgrade.Phase = "install_service"
	installed, err := selectedManager.Install(ctx)
	response.Service = &installed
	if err != nil {
		return response, err
	}
	response.Upgrade.Phase = "start_service"
	started, err := selectedManager.Start(ctx)
	response.Service = &started
	if err != nil {
		return response, err
	}
	if !startedServiceObserved(started) {
		return response, servicefault.ErrManager
	}
	response.Upgrade.ServiceRestarted = true
	response.Upgrade.Phase = "complete"
	return response, nil
}

func startedServiceObserved(status managerstate.Status) bool {
	return status.Installed && (status.State == managerstate.StateRunning || status.State == managerstate.StateRegistered)
}

// The Native profile-directory lock excludes supported serve/service startups.
// SDK writers independently own profile and identity leases through each commit.
func (c Installation) applyUpgrade(ctx context.Context, local deviceclient.LocalContextInfo, executable string, progress *gatewayreply.UpgradeObservation, response *gatewayreply.Response) error {
	inactive, err := c.Native.Dependencies.Client.RuntimeInactive(ctx, c.Profile)
	if err != nil {
		return err
	}
	if !inactive {
		return servicefault.ErrPending
	}
	before, err := c.Native.Dependencies.Client.Status(ctx, c.Profile)
	if err != nil {
		return err
	}
	if before.IdentityInUse || before.DeviceID == "" || before.CredentialGeneration == 0 {
		return deviceclient.ErrEnrollment
	}
	if err = c.Native.Run(ctx, local, executable, progress); err != nil {
		return err
	}
	return profileselection.Commit(ctx, c.Native.Dependencies.Selected(c.Profile), local, executable, before, progress, response)
}
