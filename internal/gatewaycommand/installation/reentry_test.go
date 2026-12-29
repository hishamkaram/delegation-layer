package installation_test

import (
	"context"
	"errors"
	"flag"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer-gateway/deviceclient"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/foreground"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/input"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/installation"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/internal/foregroundstop"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/options"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/reply"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/rootcontext"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/sdk"
	"github.com/hishamkaram/delegation-layer/internal/gatewaycommand/testsupport/commandfixture"
	"github.com/hishamkaram/delegation-layer/internal/installation/activation"
	"github.com/hishamkaram/delegation-layer/internal/installation/interrupt"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"github.com/hishamkaram/delegation-layer/internal/testutil/raceenv"
	"github.com/hishamkaram/delegation-layer/internal/verifiedexec"
)

// The child owns the connector. A successful handoff replaces that process,
// so the parent owns the temporary root and the only Wait. The SDK is a
// fixture and the selected executable reports its arguments without network I/O.
func TestManualGatewayReentersSelectedExecutableAfterRelease(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(program, "-test.run=^TestGatewayReentryHelper$", hanglimit.ChildTimeout)
	cmd.Dir = home
	cmd.Env = raceenv.Prepare([]string{"HOME=" + home, "DL_REENTRY_HOME=" + home, "PATH=/usr/bin:/bin"})
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("foreground handoff: %v %s", err, out)
	}
	root := filepath.Join(home, "state")
	want := "--root " + root + " gateway serve --profile " + filepath.Join(root, "gateway") +
		" --gateway-handoff=upgrade-v1:0123456789abcdef0123456789abcdef\n"
	if string(out) != want {
		t.Fatalf("wrong replacement invocation: %q", out)
	}
}

func TestGatewayReentryHelper(t *testing.T) {
	home := os.Getenv("DL_REENTRY_HOME")
	if home == "" {
		return
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	root, observed, err := rootcontext.Inspect(ctx, filepath.Join(home, "state"), predicate.Default(), true)
	if err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(root, "gateway")
	if err = os.Mkdir(profile, 0o700); err != nil {
		t.Fatal(err)
	}
	next, err := verifiedexec.LocatePath("/bin/echo")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(next, filepath.Join(home, "delegate")); err != nil {
		t.Fatal(err)
	}
	client := &handoffRuntime{ctx: ctx, next: next, bin: home}
	client.deps = commandfixture.Dependencies(t, client)
	client.deps.Environment = []string{"PATH=/usr/bin:/bin"}
	client.Local = deviceclient.LocalContextInfo{
		DelegateRoot: root, DelegateRootContext: observed.RootToken, DelegateExecutable: client.deps.Executable,
	}
	_, err = foreground.Serve(ctx, client.deps.Selected(profile), reply.Response{})
	t.Fatalf("gateway returned instead of entering replacement: %v", err)
}

func TestManualGatewayInterruptSurvivesPausedHandoff(t *testing.T) {
	for _, cause := range []error{interrupt.ErrRequested, context.Canceled} {
		t.Run(cause.Error(), func(t *testing.T) {
			checkInterruptedConnector(t, cause)
		})
	}
}

func checkInterruptedConnector(t *testing.T, cause error) {
	t.Helper()
	ctx, c, deps := manualFixture(t)
	next, err := verifiedexec.LocatePath("/bin/echo")
	if err != nil {
		t.Fatal(err)
	}
	svc, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	r := &handoffRuntime{ctx: ctx, next: next, bin: t.TempDir(), deps: deps, connector: *c, interrupted: func() { cancel(cause) }}
	r.deps.Client = r
	profile := filepath.Join(c.Local.DelegateRoot, "gateway")
	if _, err = foreground.Serve(svc, r.deps.Selected(profile), reply.Response{}); err != nil {
		t.Fatal(err)
	}
	if !r.inactive || !r.snapshot.Active || r.changed != 1 {
		t.Fatal("did not interrupt an active manual handoff after pause")
	}
	needed, err := installation.ShouldResume(ctx, r.snapshot, r.deps)
	if err != nil || needed != errors.Is(cause, context.Canceled) {
		t.Fatalf("login would restart connector = %t, cause = %v, err = %v", needed, cause, err)
	}
	if needed {
		return
	}
	if err = installation.Resume(ctx, r.snapshot, next, r.deps); err != nil {
		t.Fatalf("resume waited for an intentionally stopped profile: %v", err)
	}
	checkStopScope(t, ctx, r)
}

func checkStopScope(t *testing.T, ctx context.Context, r *handoffRuntime) {
	t.Helper()
	other := r.snapshot
	other.Profile = filepath.Join(t.TempDir(), "other")
	if needed, err := installation.ShouldResume(ctx, other, r.deps); err != nil || !needed {
		t.Fatalf("stop leaked into an independent profile: %v", err)
	}
	if err := activation.WithLease(ctx, func(l *activation.Lease) error {
		state := l.Snapshot()
		current := state.Change
		state.Change = nil
		if saveErr := l.Save(state); saveErr != nil {
			return saveErr
		}
		current.Operation = "upgrade-v1:1123456789abcdef0123456789abcdef"
		current.Phase = activation.Preparing
		state.Change = current
		return l.Save(state)
	}); err != nil {
		t.Fatal(err)
	}
	if needed, err := installation.ShouldResume(ctx, r.snapshot, r.deps); err != nil || !needed {
		t.Fatalf("stop leaked into a later operation: %v", err)
	}
}

type handoffRuntime struct {
	interrupted func()
	connector
	ctx      context.Context
	next     string
	bin      string
	deps     options.Dependencies
	snapshot installation.Snapshot
}

func (r *handoffRuntime) OpenRuntime(context.Context, string) (sdk.Runtime, error) { return r, nil }

func (r *handoffRuntime) Serve(ctx context.Context) error {
	s, err := installation.Inspect(ctx, r.Local.DelegateRoot, "", r.deps.Executable, r.deps)
	if err != nil || !s.Active || s.Managed {
		return errors.Join(errors.New("expected an active manual connector"), err)
	}
	r.snapshot = s
	if err = r.phase(activation.Preparing); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}

func (r *handoffRuntime) Close() error {
	r.inactive = true
	if err := installation.Pause(r.ctx, r.snapshot, r.deps); err != nil {
		return err
	}
	for _, phase := range []activation.Phase{activation.Granted, activation.Resuming} {
		if err := r.phase(phase); err != nil {
			return err
		}
	}
	// Rebind under the real startup lock without awaiting our own re-entry.
	if err := installation.PrepareLogin(r.ctx, r.snapshot, r.next, r.deps); err != nil {
		return err
	}
	if r.changed != 1 || r.ConnectCalls != 0 {
		return errors.New("unexpected installation update or enrollment")
	}
	if r.interrupted != nil {
		r.interrupted()
	}
	return nil
}

func (r *handoffRuntime) phase(phase activation.Phase) error {
	binding := activation.Binding{Root: r.Local.DelegateRoot, Installation: activation.Installation{Bin: r.bin, Channel: "shell"}}
	change := activation.Change{
		Operation: "upgrade-v1:0123456789abcdef0123456789abcdef", Phase: phase,
		Installation: binding.Installation, Roots: []string{binding.Root}, Target: r.bin, Plan: []byte("{}"),
	}
	return activation.WithLease(r.ctx, func(l *activation.Lease) error {
		return l.Save(activation.State{Schema: 1, Bindings: []activation.Binding{binding}, Change: &change})
	})
}

type offeredConnector struct {
	*handoffRuntime
	cancel context.CancelCauseFunc
	cause  error
}

func (r *offeredConnector) OpenRuntime(context.Context, string) (sdk.Runtime, error) {
	r.inactive = false
	return r, nil
}

func (r *offeredConnector) Serve(ctx context.Context) error {
	r.cancel(r.cause)
	<-ctx.Done()
	return nil
}

func (r *offeredConnector) Close() error {
	r.inactive = true
	// The SDK identity is now available to a competing foreground start.
	// A late stop from this owner must never override that new start.
	needed, err := installation.ShouldResume(r.ctx, r.snapshot, r.deps)
	if err != nil || needed != errors.Is(r.cause, context.Canceled) {
		return errors.Join(errors.New("wrong restart intent at SDK release"), err)
	}
	return nil
}

func TestManualStopDuringOfferAndLaterExplicitRestart(t *testing.T) {
	ctx, c, deps := manualFixture(t)
	r := &offeredConnector{handoffRuntime: &handoffRuntime{ctx: ctx, bin: t.TempDir(), deps: deps, connector: *c}}
	r.deps.Client = r
	root := r.Local.DelegateRoot
	profile := filepath.Join(root, "gateway")
	// The upgrader already observed this active profile before displaying --ask.
	snap, err := installation.Inspect(ctx, root, "", deps.Executable, r.deps)
	if err != nil || !snap.Active || snap.Managed {
		t.Fatalf("active foreground profile: %+v %v", snap, err)
	}
	r.snapshot = snap
	if err = r.phase(activation.Offered); err != nil {
		t.Fatal(err)
	}
	for _, cause := range []error{interrupt.ErrRequested, context.Canceled, interrupt.ErrRequested} {
		svc, cancel := context.WithCancelCause(ctx)
		r.cancel, r.cause = cancel, cause
		_, err = foreground.Serve(svc, r.deps.Selected(profile), reply.Response{})
		cancel(nil)
		if err != nil || !r.inactive {
			t.Fatalf("foreground exit: %v", err)
		}
		needed, checkErr := installation.ShouldResume(ctx, snap, r.deps)
		if checkErr != nil || needed != errors.Is(cause, context.Canceled) {
			t.Errorf("restart after %v during offer = %t, err=%v", cause, needed, checkErr)
		}
	}
	for _, phase := range []activation.Phase{activation.Preparing, activation.Granted, activation.Resuming} {
		if err = r.phase(phase); err != nil {
			t.Fatal(err)
		}
	}
	if needed, checkErr := installation.ShouldResume(ctx, snap, r.deps); checkErr != nil || needed {
		t.Errorf("accepting the offer lost explicit stop: %v %v", needed, checkErr)
	}
}

type closingConnector struct {
	*connector
}

func (c closingConnector) RuntimeInactive(_ context.Context, profile string) (bool, error) {
	// The live owner publishes a stop and releases the identity during the
	// recovery probe. The answer to the probe reflects the released lease.
	if err := foregroundstop.Record(c.Local.DelegateRoot, profile); err != nil {
		return false, err
	}
	c.inactive = true
	return true, nil
}

func TestLoginChecksStopAfterIdentityRelease(t *testing.T) {
	ctx, c, deps := manualFixture(t)
	r := &handoffRuntime{ctx: ctx, bin: t.TempDir(), deps: deps, connector: *c}
	root := r.Local.DelegateRoot
	s, err := installation.Inspect(ctx, root, "", deps.Executable, deps)
	if err != nil || !s.Active || s.Managed {
		t.Fatalf("expected active manual profile: %v %v", s, err)
	}
	for _, phase := range []activation.Phase{activation.Preparing, activation.Granted, activation.Resuming} {
		if err = r.phase(phase); err != nil {
			t.Fatal(err)
		}
	}
	deps.Client = closingConnector{c}
	needed, err := installation.ShouldResume(ctx, s, deps)
	if err != nil || needed || !c.inactive {
		t.Fatalf("interrupted connector restarted after releasing its identity: %t %v", needed, err)
	}
}

type lateStart struct {
	*connector
	opened bool
}

func (c *lateStart) OpenRuntime(context.Context, string) (sdk.Runtime, error) {
	c.opened = true
	return nil, errors.New("runtime acquisition observed")
}

func TestDelayedAutomaticStartCannotOverrideForegroundStop(t *testing.T) {
	ctx, c, deps := manualFixture(t)
	r := &handoffRuntime{ctx: ctx, bin: t.TempDir(), deps: deps, connector: *c}
	root := r.Local.DelegateRoot
	profile := filepath.Join(root, "gateway")
	for _, phase := range []activation.Phase{activation.Preparing, activation.Granted, activation.Resuming} {
		if err := r.phase(phase); err != nil {
			t.Fatal(err)
		}
	}
	client := &lateStart{connector: c}
	deps.Client = client
	const op = "upgrade-v1:0123456789abcdef0123456789abcdef"
	start := func(operation string) bool {
		client.opened = false
		q := input.Arguments{Action: "serve", Profile: profile}
		if operation != "" {
			s := installation.Snapshot{Root: root, Profile: profile, Active: true}
			args := s.LoginArgs(root, operation)
			flags := flag.NewFlagSet("serve", flag.ContinueOnError)
			input.RegisterFlags(flags, &q)
			if err := flags.Parse(args[4:]); err != nil || q.Validate(flags.Args()) != nil || q.HandoffOperation != operation || q.Profile != profile {
				t.Fatalf("bad automatic restart arguments: %v %v", args, err)
			}
		}
		gatewaycommand.Run(ctx, q, root, true, io.Discard, io.Discard, deps)
		return client.opened
	}
	if start("upgrade-v1:1123456789abcdef0123456789abcdef") {
		t.Error("unrelated login opened the connector")
	}
	if !start(op) {
		t.Fatal("matching login did not reach the SDK")
	}
	if err := foregroundstop.Record(root, profile); err != nil {
		t.Fatal(err)
	}
	if start(op) {
		t.Error("login job submitted before a user stop still opened the connector")
	}
	if !start("") {
		t.Error("blocked an explicit later restart")
	}
	if present, err := foregroundstop.Requested(root, profile); !present || err != nil {
		t.Fatalf("failed startup consumed the stop: %v %v", present, err)
	}
}

type stopDuringOpen struct {
	*connector
	served, closed bool
}

func (c *stopDuringOpen) OpenRuntime(_ context.Context, profile string) (sdk.Runtime, error) {
	if err := foregroundstop.Record(c.Local.DelegateRoot, profile); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *stopDuringOpen) Serve(context.Context) error {
	c.served = true
	return nil
}

func (c *stopDuringOpen) Close() error {
	c.closed = true
	return nil
}

func TestAutomaticRecoveryRechecksStopBeforeServing(t *testing.T) {
	ctx, c, deps := manualFixture(t)
	r := &handoffRuntime{ctx: ctx, bin: t.TempDir(), deps: deps, connector: *c}
	for _, phase := range []activation.Phase{activation.Preparing, activation.Restoring, activation.Returning} {
		if err := r.phase(phase); err != nil {
			t.Fatal(err)
		}
	}
	client := &stopDuringOpen{connector: c}
	deps.Client = client
	root := c.Local.DelegateRoot
	q := input.Arguments{Action: "serve", Profile: filepath.Join(root, "gateway"), HandoffOperation: "upgrade-v1:0123456789abcdef0123456789abcdef"}
	gatewaycommand.Run(ctx, q, root, true, io.Discard, io.Discard, deps)
	if !client.closed || client.served {
		t.Fatalf("stopped automatic connector served=%t closed=%t", client.served, client.closed)
	}
	if stopped, err := foregroundstop.Requested(root, q.Profile); !stopped || err != nil {
		t.Fatalf("automatic startup consumed stop: %v %v", stopped, err)
	}
}
