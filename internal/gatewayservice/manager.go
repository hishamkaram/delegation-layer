package gatewayservice

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/managerstate"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"

	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/commandoutput"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/deadline"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/restart"

	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
)

func (m *Manager) invoke(ctx context.Context, args ...string) (Result, error) {
	if err := deadline.Require(ctx); err != nil {
		return Result{}, err
	}
	result, err := m.config.Runner.Run(ctx, m.config.ManagerExecutable, args)
	if err != nil {
		return Result{}, errors.Join(servicefault.ErrManager, err)
	}
	if len(result.Stdout) > commandoutput.MaxBytes || result.ExitCode < 0 || result.ExitCode > 255 {
		return Result{}, servicefault.ErrManager
	}
	return result, nil
}

func (m *Manager) requireCommand(ctx context.Context, args ...string) error {
	result, err := m.invoke(ctx, args...)
	if err != nil || result.ExitCode != 0 {
		return errors.Join(servicefault.ErrManager, err)
	}
	return nil
}

func (m *Manager) gui(ctx context.Context) error {
	if m.config.Platform == servicedef.Linux {
		return nil
	}
	code, err := m.probe(ctx, "print", m.guiDomain())
	if err != nil || code != 0 {
		return errors.Join(servicefault.ErrGUIRequired, err)
	}
	return nil
}

func (m *Manager) probe(ctx context.Context, args ...string) (int, error) {
	if err := deadline.Require(ctx); err != nil {
		return -1, err
	}
	code, err := m.config.Runner.Probe(ctx, m.config.ManagerExecutable, args)
	if err != nil {
		return -1, errors.Join(servicefault.ErrManager, err)
	}
	if code < 0 || code > 255 {
		return -1, servicefault.ErrManager
	}
	return code, nil
}

func (m *Manager) guiDomain() string { return "gui/" + strconv.Itoa(m.config.UID) }
func (m *Manager) target() string    { return m.guiDomain() + "/" + m.name }

// Install publishes only an exact private service definition. A failed manager
// reload/enable retains that definition for an explicit idempotent retry.
func (m *Manager) Install(ctx context.Context) (status managerstate.Status, resultErr error) {
	resultErr = m.WithProfileLock(ctx, func() error {
		if err := m.requireSourceExecutable(); err != nil {
			return err
		}
		var err error
		status, err = m.mutationStatus(ctx)
		if err != nil {
			return err
		}
		if !status.Installed {
			if err = m.installUnit(); err != nil {
				return err
			}
		} else if err = m.barrierInstalledUnit(); err != nil {
			return err
		}
		status.Installed = true
		if m.config.Platform == servicedef.Linux {
			if err = m.requireCommand(ctx, "--user", "daemon-reload"); err != nil {
				return err
			}
			return m.requireCommand(ctx, "--user", "enable", m.filename)
		}
		return nil
	})
	return status, resultErr
}

func (m *Manager) Start(ctx context.Context) (status managerstate.Status, resultErr error) {
	resultErr = m.WithProfileLock(ctx, func() error {
		var err error
		status, err = m.start(ctx)
		return err
	})
	return status, resultErr
}

func (m *Manager) start(ctx context.Context) (status managerstate.Status, err error) {
	if err = m.requireSourceExecutable(); err != nil {
		return status, err
	}

	status, err = m.status(ctx)
	if err != nil {
		return status, err
	}
	if !status.Installed {
		return status, servicedef.ErrConfiguration
	}
	if m.config.Platform == servicedef.Linux {
		err = m.requireCommand(ctx, "--user", "start", m.filename)
	} else if status.State == managerstate.StateAbsent {
		err = m.requireCommand(ctx, "bootstrap", m.guiDomain(), m.unitPath())
	} else {
		err = m.requireCommand(ctx, "kickstart", m.target())
	}
	if err != nil {
		return status, err
	}
	status, err = m.status(ctx)
	if err != nil {
		return status, err
	}
	if status.State != managerstate.StateRunning && status.State != managerstate.StateRegistered {
		return status, servicefault.ErrManager
	}
	return status, nil
}

func (m *Manager) Status(ctx context.Context) (status managerstate.Status, resultErr error) {
	resultErr = m.WithProfileLock(ctx, func() error {
		var err error
		status, err = m.status(ctx)
		return err
	})
	return status, resultErr
}

func (m *Manager) status(ctx context.Context) (managerstate.Status, error) {
	if err := m.gui(ctx); err != nil {
		return managerstate.Status{Name: m.name, State: managerstate.StateUnknown}, err
	}
	present, err := m.readUnit()
	if err != nil {
		return managerstate.Status{Name: m.name, Installed: present, State: managerstate.StateUnknown}, err
	}
	return m.managerStatus(ctx, present)
}

// Stop joins confirmation of both exact manager inactivity and the profile
// owner's runtime lease. It never waits for, cancels or signals Native tasks.
func (m *Manager) Stop(ctx context.Context) (status managerstate.Status, resultErr error) {
	resultErr = m.WithProfileLock(ctx, func() error {
		var err error
		status, err = m.explicitStop(ctx)
		return err
	})
	return status, resultErr
}

func (m *Manager) explicitStop(ctx context.Context) (managerstate.Status, error) {
	status, err := m.stop(ctx)
	if err != nil {
		return status, err
	}
	return status, restart.Cancel(m.config.ProfileDirectory, m.unitPath(), m.config.Executable)
}

func (m *Manager) stop(ctx context.Context) (managerstate.Status, error) {
	status, err := m.mutationStatus(ctx)
	if err != nil {
		return status, err
	}
	if status.State != managerstate.StateAbsent && status.State != managerstate.StateInactive {
		if m.config.Platform == servicedef.Linux {
			err = m.requireCommand(ctx, "--user", "--no-block", "stop", m.filename)
		} else {
			err = m.requireCommand(ctx, "bootout", m.target())
		}
		status.StopRequested = true
		if err != nil {
			status.State = managerstate.StatePending
			return status, err
		}
	}
	for {
		observed, stopped, readErr := m.stoppedObservation(ctx, status)
		if readErr != nil {
			return observed, readErr
		}
		if stopped {
			return observed, nil
		}
		status = observed
		status.State = managerstate.StatePending
		timer := time.NewTimer(25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return status, errors.Join(servicefault.ErrPending, ctx.Err())
		case <-timer.C:
		}
	}
}

func (m *Manager) stoppedObservation(ctx context.Context, previous managerstate.Status) (managerstate.Status, bool, error) {
	observed, err := m.status(ctx)
	observed.StopRequested = previous.StopRequested
	if err != nil {
		observed.State = managerstate.StatePending
		return observed, false, errors.Join(servicefault.ErrPending, err)
	}
	if !previous.Installed && observed.Installed {
		observed.State = managerstate.StateUnknown
		return observed, false, servicefault.ErrServiceChanged
	}
	inactive, err := m.config.RuntimeInactive(ctx)
	if err != nil {
		observed.State = managerstate.StatePending
		return observed, false, errors.Join(servicefault.ErrPending, err)
	}
	return observed, inactive && (observed.State == managerstate.StateAbsent || observed.State == managerstate.StateInactive), nil
}

// Uninstall removes only this exact inactive service. Pending or uncertain
// stop retains its unit, profile and Native state for safe reconciliation.
func (m *Manager) Uninstall(ctx context.Context) (status managerstate.Status, resultErr error) {
	resultErr = m.WithProfileLock(ctx, func() error {
		var err error
		status, err = m.explicitStop(ctx)
		if err != nil {
			return err
		}
		if !status.Installed {
			return m.barrierUnitAbsence()
		}
		if m.config.Platform == servicedef.Linux {
			if err = m.requireCommand(ctx, "--user", "disable", m.filename); err != nil {
				return err
			}
		}
		removed, removeErr := m.removeUnit()
		if removed && m.config.Platform == servicedef.Linux {
			removeErr = errors.Join(removeErr, m.requireCommand(ctx, "--user", "daemon-reload"))
		}
		if removeErr != nil {
			return removeErr
		}
		status.Installed = false
		return nil
	})
	return status, resultErr
}
