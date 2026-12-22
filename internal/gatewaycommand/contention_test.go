package gatewaycommand

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/connectorlease"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/foreground"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/installation"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/internal/foregroundstop"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/sdk"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/testcontext"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/interrupt"
)

type contendedStartup struct {
	connectorlease.Handoff
	holder           sdk.Runtime
	onContention     func()
	afterBusy        func() error
	attempts, served int
}

func (c *contendedStartup) release() error {
	if c.holder == nil {
		return nil
	}
	holder := c.holder
	c.holder = nil
	return holder.Close()
}

func (c *contendedStartup) OpenRuntime(ctx context.Context, profile string) (sdk.Runtime, error) {
	c.attempts++
	runtime, err := c.Handoff.OpenRuntime(ctx, profile)
	if deviceclient.IsBusy(err) && c.onContention != nil {
		c.onContention()
	}
	if deviceclient.IsBusy(err) && c.afterBusy != nil {
		return runtime, errors.Join(err, c.release(), c.afterBusy())
	}
	if err != nil {
		return runtime, err
	}
	return observedStart{Runtime: runtime, client: c, profile: profile}, nil
}

type observedStart struct {
	sdk.Runtime
	client  *contendedStartup
	profile string
}

func (s observedStart) Serve(ctx context.Context) error {
	s.client.served++
	idle, err := s.client.RuntimeInactive(ctx, s.profile)
	if idle {
		return errors.New("replacement not visible to coordinator")
	}
	return err
}

func (f *upgradeFixture) recordResume(ctx context.Context) (string, error) {
	bin := filepath.Dir(f.newExecutable)
	binding := activation.Binding{Root: f.root, Installation: activation.Installation{Bin: bin, Channel: "shell"}}
	change := activation.Change{
		Operation:    "upgrade-v1:0123456789abcdef0123456789abcdef",
		Installation: binding.Installation, Roots: []string{f.root}, Target: bin, Plan: []byte("{}"),
	}
	err := activation.WithLease(ctx, func(l *activation.Lease) error {
		for _, phase := range []activation.Phase{activation.Preparing, activation.Granted, activation.Resuming} {
			change.Phase = phase
			if err := l.Save(activation.State{Schema: 1, Bindings: []activation.Binding{binding}, Change: &change}); err != nil {
				return err
			}
		}
		return nil
	})
	return change.Operation, err
}

func (f *upgradeFixture) holdIdentity(t *testing.T, ctx context.Context, duplicate bool) *contendedStartup {
	t.Helper()
	// Hold the real SDK identity across the first open. Release it
	// only after the SDK reports that precise contention.
	holder, err := deviceclient.OpenRuntime(ctx, f.profile)
	if err != nil {
		t.Fatal(err)
	}
	client := &contendedStartup{holder: holder}
	t.Cleanup(func() {
		if closeErr := client.release(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if !duplicate {
		client.afterBusy = func() error { return nil }
	} else {
		client.holder, err = connectorlease.Claim(ctx, f.profile, client.holder)
		if err != nil {
			t.Fatal(err)
		}
	}
	return client
}

func (c *contendedStartup) check(t *testing.T, err, want error) {
	t.Helper()
	if want != nil {
		if !errors.Is(err, want) || c.served != 0 || c.attempts != 1 {
			t.Fatalf("unsafe restart or lost failure: attempts=%d served=%d err=%v", c.attempts, c.served, err)
		}
		return
	}
	if err != nil || c.served != 1 || c.attempts != 2 {
		t.Fatalf("expected one confirmed restart: attempts=%d served=%d err=%v", c.attempts, c.served, err)
	}
}

func TestGatewayRestartDuringIdentityRead(t *testing.T) {
	stop := func(f *upgradeFixture) error { return foregroundstop.Record(f.root, f.profile) }
	fault := func(*upgradeFixture) error { return deviceclient.ErrPersistence }
	for _, tc := range []struct {
		afterBusy                  func(*upgradeFixture) error
		name                       string
		login, duplicate, ordinary bool
		want                       error
	}{
		{name: "service"},
		{name: "login", login: true},
		{name: "stop during contention", login: true, afterBusy: stop, want: activation.ErrConflict},
		{name: "reader fault", login: true, afterBusy: fault, want: deviceclient.ErrPersistence},
		{name: "live connector", login: true, duplicate: true, want: deviceclient.ErrBusy},
		{name: "outside recovery", ordinary: true, want: deviceclient.ErrBusy},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			f := newUpgradeFixture(t)
			response, code := f.run(t, false)
			requireCompletedGatewayUpgrade(t, response, code)
			ctx := testcontext.Bounded(t)
			profile := f.dependencies.Selected(f.profile)
			if !tc.ordinary {
				op, err := f.recordResume(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if tc.login {
					profile.HandoffOperation = op
				}
			}
			client := f.holdIdentity(t, ctx, tc.duplicate)
			if tc.afterBusy != nil {
				client.afterBusy = func() error { return tc.afterBusy(f) }
			}
			profile.Client = client
			_, err := foreground.Serve(ctx, profile, reply.Response{})
			client.check(t, err, tc.want)
			if idle, probeErr := deviceclient.RuntimeInactive(ctx, f.profile); probeErr != nil || idle == tc.duplicate {
				t.Fatalf("unexpected SDK ownership after startup: idle=%t err=%v", idle, probeErr)
			}
		})
	}
}

func TestGatewayInterruptDuringReplacementOpen(t *testing.T) {
	for _, tc := range []struct {
		name                        string
		cause                       error
		unbound, duplicate, stopped bool
	}{
		{name: "terminal stop", cause: interrupt.ErrRequested, stopped: true},
		{name: "session lost", cause: interrupt.ErrTerminated},
		{name: "unrelated command", cause: interrupt.ErrRequested, unbound: true},
		{name: "live duplicate", cause: interrupt.ErrRequested, duplicate: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("XDG_CONFIG_HOME", t.TempDir())
			f := newUpgradeFixture(t)
			response, code := f.run(t, false)
			requireCompletedGatewayUpgrade(t, response, code)
			ctx := testcontext.Bounded(t)
			op, err := f.recordResume(ctx)
			if err != nil {
				t.Fatal(err)
			}
			client := f.holdIdentity(t, ctx, tc.duplicate)
			svc, cancel := context.WithCancelCause(ctx)
			defer cancel(nil)
			client.onContention = func() { cancel(tc.cause) }
			deps := f.dependencies
			deps.Client = client
			profile := deps.Selected(f.profile)
			if !tc.unbound {
				profile.HandoffOperation = op
			}
			_, err = foreground.Serve(svc, profile, reply.Response{})
			if !errors.Is(err, deviceclient.ErrBusy) || !errors.Is(context.Cause(svc), tc.cause) || client.served != 0 || client.attempts != 1 {
				t.Fatalf("expected interruption on contended SDK open: %v", err)
			}
			if err = client.release(); err != nil {
				t.Fatal(err)
			}
			saved := installation.Snapshot{Active: true, Root: f.root, Profile: f.profile, Previous: f.newExecutable}
			needed, err := installation.ShouldResume(ctx, saved, deps)
			if err != nil || needed == tc.stopped {
				t.Fatalf("login would resume=%v after %v, err=%v", needed, tc.cause, err)
			}
		})
	}
}

func TestGatewayInterruptBeforeHandoffInspection(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	f := newUpgradeFixture(t)
	response, code := f.run(t, false)
	requireCompletedGatewayUpgrade(t, response, code)
	ctx := testcontext.Bounded(t)
	op, err := f.recordResume(ctx)
	if err != nil {
		t.Fatal(err)
	}
	client := &contendedStartup{}
	deps := f.dependencies
	deps.Client = client
	saved := installation.Snapshot{Active: true, Root: f.root, Profile: f.profile, Previous: f.newExecutable}
	invoke := func(root, id string, cause error, wantResume bool) {
		t.Helper()
		svc, cancel := context.WithCancelCause(ctx)
		cancel(cause)
		args := input.Arguments{Action: "serve", Profile: f.profile, HandoffOperation: id}
		Run(svc, args, root, true, io.Discard, io.Discard, deps)
		needed, checkErr := installation.ShouldResume(ctx, saved, deps)
		if checkErr != nil || needed != wantResume || client.attempts != 0 {
			t.Fatalf("interrupted startup would resume=%t, opens=%d, err=%v", needed, client.attempts, checkErr)
		}
	}
	invoke(t.TempDir(), op, interrupt.ErrRequested, true)
	invoke(f.root, "upgrade-v1:1123456789abcdef0123456789abcdef", interrupt.ErrRequested, true)
	invoke(f.root, op, interrupt.ErrTerminated, true)
	invoke(f.root, op, interrupt.ErrRequested, false)
}
