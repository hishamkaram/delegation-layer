package gatewayservice

import (
	"bytes"
	"context"
	"errors"
	"os"

	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/internal/restart"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/managerstate"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Rebind keeps the existing service registration and login policy. The caller
// owns the SDK profile handoff; both decisions use the same startup lock.
// The result reports whether a previously active manager remained registered.
func (m *Manager) Rebind(ctx context.Context, path, executable string, restart bool, commit func() error) (registered bool, resultErr error) {
	resultErr = m.WithProfileLock(ctx, func() error {
		if path == "" {
			present, err := m.readUnit()
			if err != nil {
				return err
			}
			if present {
				return servicefault.ErrServiceChanged
			}
			return commit()
		}
		previous, err := m.withSelection(m.config.Executable, path)
		if err != nil {
			return err
		}
		next, err := m.withSelection(executable, path)
		if err != nil {
			return err
		}
		registered, err = previous.switchUnit(ctx, next, restart, commit)
		return err
	})
	return registered, resultErr
}

func (m *Manager) withSelection(executable, path string) (*Manager, error) {
	config := m.config
	config.Executable, config.Path = executable, path
	next, err := New(config)
	if err != nil {
		return nil, err
	}
	if !os.SameFile(m.profile, next.profile) || len(next.rendered) == 0 {
		return nil, servicedef.ErrConfiguration
	}
	next.directoryBarrier = m.directoryBarrier
	return next, nil
}

func (m *Manager) requireUnit() error {
	data, present, err := m.readUnitDefinition()
	if err != nil {
		return err
	}
	if !present || !bytes.Equal(data, m.rendered) {
		return servicefault.ErrServiceChanged
	}
	return nil
}

func (m *Manager) switchUnit(ctx context.Context, next *Manager, restore bool, commit func() error) (bool, error) {
	if err := next.requireSourceExecutable(); err != nil {
		return false, err
	}
	current, err := m.currentUnit(ctx, next)
	if err != nil {
		return false, err
	}
	status, err := current.status(ctx)
	if err != nil {
		return false, err
	}
	registered := status.State == managerstate.StateRunning || status.State == managerstate.StateRegistered
	intent := m.intent(next.config.Executable, next.config.Path)
	owed, err := intent.Pending(m.config.ProfileDirectory)
	if err != nil {
		return false, err
	}
	if owed && !restore {
		return false, servicefault.ErrServiceChanged
	}
	if err = commit(); err != nil {
		return false, err
	}
	if current.config.Executable == next.config.Executable {
		return next.restoreRegistration(ctx, registered, owed)
	}
	if restore && registered && !owed {
		if err = intent.Begin(m.config.ProfileDirectory); err != nil {
			return false, err
		}
		owed = true
	}
	return current.replace(ctx, next, registered, owed)
}

func (m *Manager) replace(ctx context.Context, next *Manager, registered, owed bool) (bool, error) {
	if registered {
		if _, err := m.stop(ctx); err != nil {
			return false, err
		}
	}
	if err := next.publishUnit(m); err != nil {
		return false, err
	}
	if err := next.confirmUnit(ctx); err != nil {
		return false, err
	}
	return next.restoreRegistration(ctx, false, owed)
}

func (m *Manager) restoreRegistration(ctx context.Context, registered, owed bool) (bool, error) {
	if !owed || registered && m.config.Platform != servicedef.MacOS {
		return registered, nil
	}
	// launchd keeps a loaded label even after its process has exited. Only
	// kickstart a pending handoff if no SDK owner has opened the profile.
	if registered {
		inactive, err := m.config.RuntimeInactive(ctx)
		if err != nil || !inactive {
			return true, err
		}
	}
	_, err := m.start(ctx)
	return err == nil, err
}

func (m *Manager) intent(executable, path string) restart.Intent {
	return restart.Intent{Unit: m.unitPath(), Previous: m.config.Executable, Target: executable, PATH: path}
}

// ConfirmRebind is called only after the SDK has acquired its runtime lease.
// A manager acknowledgement alone cannot retire a recovery obligation.
func (m *Manager) ConfirmRebind(ctx context.Context, path, executable string) error {
	return m.WithProfileLock(ctx, func() error {
		inactive, err := m.config.RuntimeInactive(ctx)
		if err != nil {
			return err
		}
		if inactive {
			return servicefault.ErrPending
		}
		return m.intent(executable, path).Finish(m.config.ProfileDirectory)
	})
}

func (m *Manager) confirmUnit(ctx context.Context) error {
	if err := m.barrierInstalledUnit(); err != nil {
		return err
	}
	if m.config.Platform == servicedef.Linux {
		return m.requireCommand(ctx, "--user", "daemon-reload")
	}
	return nil
}

func (m *Manager) currentUnit(ctx context.Context, next *Manager) (*Manager, error) {
	current := m
	if err := m.requireUnit(); err != nil {
		if !prooferr.AllErrorCauses(err, func(cause error) bool { return errors.Is(cause, servicedef.ErrForeignService) }) {
			return nil, err
		}
		if targetErr := next.requireUnit(); targetErr != nil {
			return nil, errors.Join(err, targetErr)
		}
		// Recovery after the rename still owes the durability and reload barriers.
		if targetErr := next.confirmUnit(ctx); targetErr != nil {
			return nil, targetErr
		}
		current = next
	}
	return current, nil
}
