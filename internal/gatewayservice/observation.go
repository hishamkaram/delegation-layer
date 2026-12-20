package gatewayservice

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/systemd"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/managerstate"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"

	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
)

func (m *Manager) managerStatus(ctx context.Context, installed bool) (managerstate.Status, error) {
	if m.config.Platform == servicedef.MacOS {
		return m.macManagerStatus(ctx, installed)
	}
	return m.linuxManagerStatus(ctx, installed)
}

func (m *Manager) macManagerStatus(ctx context.Context, installed bool) (managerstate.Status, error) {
	status := managerstate.Status{Name: m.name, Installed: installed, State: managerstate.StateUnknown}
	code, err := m.probe(ctx, "print", m.target())
	if err != nil {
		return status, err
	}
	switch code {
	case 0:
		if !installed {
			return status, servicedef.ErrForeignService
		}
		status.State = managerstate.StateRegistered
	case 113:
		// The target may disappear during logout. A missing label establishes
		// dated absence only while the same user's GUI domain remains available.
		if err = m.gui(ctx); err != nil {
			return status, err
		}
		status.State = managerstate.StateAbsent
	default:
		return status, servicefault.ErrManager
	}
	return status, nil
}

func (m *Manager) linuxManagerStatus(ctx context.Context, installed bool) (managerstate.Status, error) {
	properties, err := m.linuxProperties(ctx)
	if err != nil {
		return managerstate.Status{Name: m.name, Installed: installed, State: managerstate.StateUnknown}, err
	}
	return systemd.Observe(properties, installed, m.name, m.unitPath())
}

func (m *Manager) linuxProperties(ctx context.Context) (map[string]string, error) {
	result, err := m.invoke(ctx, "--user", "--no-pager", "show", m.filename, systemd.PropertyArgument)
	if err != nil || result.ExitCode != 0 {
		return nil, errors.Join(servicefault.ErrManager, err)
	}
	return systemd.Parse(result.Stdout)
}
