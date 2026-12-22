package gatewayservice

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"testing"

	servicedef "github.com/hishamkaram/delegation-layer/internal/gatewayservice/definition"
	"github.com/hishamkaram/delegation-layer/internal/gatewayservice/servicefault"
)

func TestRebindPreservesServicePolicyAndExplicitStop(t *testing.T) {
	for _, platform := range []servicedef.Platform{servicedef.MacOS, servicedef.Linux} {
		t.Run(string(platform), func(t *testing.T) {
			t.Run("active", func(t *testing.T) { checkRebind(t, platform, true) })
			t.Run("stopped", func(t *testing.T) { checkRebind(t, platform, false) })
		})
	}
}

func checkRebind(t *testing.T, platform servicedef.Platform, active bool) {
	t.Helper()
	f := serviceWithReplaceableExecutable(t, platform)
	m := f.manager
	if !active {
		if _, err := m.Stop(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	calls := len(f.runner.calls)
	config := m.config
	config.Executable = config.ManagerExecutable
	candidate, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		registered, rebindErr := m.Rebind(f.ctx, config.Path, config.Executable, true, func() error { return nil })
		if rebindErr != nil || registered != active || f.runner.active != active {
			t.Fatalf("service state changed: registered %t active %t err %v", registered, f.runner.active, rebindErr)
		}
	}
	data, err := os.ReadFile(candidate.unitPath())
	if err != nil || !bytes.Equal(data, candidate.rendered) {
		t.Fatalf("replacement lost installation context: %v", err)
	}
	for _, call := range f.runner.calls[calls:] {
		if slices.Contains(call, "enable") || slices.Contains(call, "disable") {
			t.Fatalf("login policy was changed: %q", call)
		}
	}
}

func TestRebindRefusesChangedPATHBeforeProfileMutation(t *testing.T) {
	f := serviceWithReplaceableExecutable(t, servicedef.MacOS)
	m := f.manager
	committed := false
	_, err := m.Rebind(f.ctx, "/usr/bin:/different", m.config.ManagerExecutable, true, func() error { committed = true; return nil })
	if err == nil || committed || !f.runner.active {
		t.Fatalf("unexpected profile or service change: committed %t err %v", committed, err)
	}
	data, err := os.ReadFile(m.unitPath())
	if err != nil || !bytes.Equal(data, m.rendered) {
		t.Fatalf("stale handoff replaced unit: %v", err)
	}
}

func TestRebindRecoversFailedServiceStartUnlessUserStopped(t *testing.T) {
	for _, platform := range []servicedef.Platform{servicedef.MacOS, servicedef.Linux} {
		t.Run(string(platform), func(t *testing.T) {
			t.Run("retry", func(t *testing.T) { checkRebindRecovery(t, platform, false) })
			t.Run("user_stop", func(t *testing.T) { checkRebindRecovery(t, platform, true) })
		})
	}
}

func checkRebindRecovery(t *testing.T, platform servicedef.Platform, stop bool) {
	t.Helper()
	f := serviceWithReplaceableExecutable(t, platform)
	previous := f.manager.config
	target := previous
	target.Executable = target.ManagerExecutable
	f.runner.faultOperation = "bootstrap"
	if platform == servicedef.Linux {
		f.runner.faultOperation = "start"
	}
	f.runner.faultResult = Result{ExitCode: 1}
	rebind := func() (bool, error) {
		reopened, err := New(previous)
		if err != nil {
			return false, err
		}
		return reopened.Rebind(f.ctx, previous.Path, target.Executable, true, func() error { return nil })
	}
	if _, err := rebind(); err == nil || f.runner.active {
		t.Fatalf("failed manager start reported success: %v", err)
	}
	f.runner.faultOperation = ""
	if stop {
		current, err := New(target)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = current.Stop(f.ctx); err != nil {
			t.Fatal(err)
		}
	}
	registered, err := rebind()
	if err != nil || registered == stop || f.runner.active == stop {
		t.Fatalf("retry after start error: explicit stop %t, service active %t, registered %t, error %v", stop, f.runner.active, registered, err)
	}
	if !stop {
		checkConfirmation(t, f, target)
	}
}

func checkConfirmation(t *testing.T, f *serviceFixture, target Config) {
	t.Helper()
	previous := f.manager.config
	confirm := func() error { return f.manager.ConfirmRebind(f.ctx, previous.Path, target.Executable) }
	if err := confirm(); !errors.Is(err, servicefault.ErrPending) {
		t.Fatalf("registration resolved without a running connector: %v", err)
	}
	// A manager can keep a loaded job after the new process exits before
	// opening the SDK. A pending restart must still be recoverable.
	f.runner.active = false
	registered, err := f.manager.Rebind(f.ctx, previous.Path, target.Executable, true, func() error { return nil })
	if err != nil || !registered || !f.runner.active {
		t.Fatalf("registered but exited connector not restarted: %v", err)
	}
	f.inactive.Store(false)
	if err = confirm(); err != nil {
		t.Fatal(err)
	}
	f.inactive.Store(true)
	f.runner.active, f.runner.loaded = false, target.Platform == servicedef.Linux
	registered, err = f.manager.Rebind(f.ctx, previous.Path, target.Executable, true, func() error { return nil })
	if err != nil || registered || f.runner.active {
		t.Fatalf("confirmed restart was replayed after a later stop: %v", err)
	}
}
