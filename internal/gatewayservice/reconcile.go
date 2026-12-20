package gatewayservice

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/systemd"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/managerstate"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"

	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
)

// mutationStatus is called once under the profile lock by Install or the
// initial Stop decision. Status/Start and later stop polls never reconcile.
func (m *Manager) mutationStatus(ctx context.Context) (managerstate.Status, error) {
	if m.config.Platform != servicedef.Linux {
		return m.status(ctx)
	}
	present, err := m.readUnit()
	if err != nil {
		return managerstate.Status{Name: m.name, Installed: present, State: managerstate.StateUnknown}, err
	}
	if present {
		return m.linuxManagerStatus(ctx, true)
	}
	return m.reconcileAbsentLinux(ctx)
}

func (m *Manager) reconcileAbsentLinux(ctx context.Context) (managerstate.Status, error) {
	unknown := managerstate.Status{Name: m.name, State: managerstate.StateUnknown}
	properties, err := m.linuxProperties(ctx)
	if err != nil {
		return unknown, err
	}
	if !systemd.ReloadHint(properties, m.unitPath()) {
		return systemd.Observe(properties, false, m.name, m.unitPath())
	}
	// The cache hint permits only a global refresh, never a targeted control
	// or adoption of the vanished definition. There is no retry loop.
	if err = m.requireCommand(ctx, "--user", "daemon-reload"); err != nil {
		return unknown, err
	}
	properties, err = m.linuxProperties(ctx)
	if err != nil {
		return unknown, err
	}
	// Check the file after the refreshed observation too: show can race a
	// separate writer, and fresh cache data never grants file ownership.
	present, err := m.readUnit()
	if err != nil {
		return managerstate.Status{Name: m.name, Installed: present, State: managerstate.StateUnknown}, err
	}
	if present {
		return managerstate.Status{Name: m.name, Installed: true, State: managerstate.StateUnknown}, servicefault.ErrServiceChanged
	}
	return systemd.Observe(properties, false, m.name, m.unitPath())
}
