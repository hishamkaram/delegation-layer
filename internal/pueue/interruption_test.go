package pueue

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/commandstatus"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/commandclass"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/queuefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/commandlog"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/testsupport/ownerpath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// callerTermination ends a caller's own context before a supervisor command
// starts, with the cause that context then reports.
type callerTermination struct {
	context func() context.Context
	cause   error
}

func callerTerminations(t *testing.T) map[string]callerTermination {
	t.Helper()
	return map[string]callerTermination{
		"cancelled": {
			context: func() context.Context {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx
			},
			cause: context.Canceled,
		},
		"expired": {
			context: func() context.Context {
				ctx, cancel := context.WithDeadline(context.Background(), time.Unix(0, 0))
				t.Cleanup(cancel)
				return ctx
			},
			cause: context.DeadlineExceeded,
		},
	}
}

func callerInterruptionTestOptions(fake *fakeSupervisor) Options {
	return Options{PrivateGenerationGuard: allowPrivateGenerationForTest{}, DaemonStartGuard: allowDaemonStartForTest{}, Environment: fake.environment, ObservationTimeout: 10 * time.Second}
}

// supervisorCommandCount counts logged invocations of one supervisor command.
// The fake logs only commands that started, so an absent log means none did.
func supervisorCommandCount(t *testing.T, fake *fakeSupervisor, command string) int {
	t.Helper()
	if _, err := os.Stat(fake.logPath); errors.Is(err, os.ErrNotExist) {
		return 0
	} else if err != nil {
		t.Fatal(err)
	}
	return commandlog.Count(commandlog.Read(t, fake.logPath), command)
}

func requirePureCallerInterruption(t *testing.T, err, cause, fault error) {
	t.Helper()
	if !errors.Is(err, cause) || !prooferr.ContextInterruptionOnly(err) || errors.Is(err, fault) {
		t.Fatalf("error = %v, want only the caller's %v without %v", err, cause, fault)
	}
}

// TestBindPreStartCallerInterruptionIsNotBindingFault proves that a version
// probe the caller's ended context prevented from starting reports that
// interruption, not binding drift. The probe never ran, so it is no evidence
// about the binding (#220).
func TestBindPreStartCallerInterruptionIsNotBindingFault(t *testing.T) {
	for name, termination := range callerTerminations(t) {
		t.Run("Bind "+name, func(t *testing.T) {
			requireInterruptedBind(t, termination)
		})
		t.Run("BindSaved "+name, func(t *testing.T) {
			requireInterruptedBindSaved(t, termination)
		})
	}
}

func requireInterruptedBind(t *testing.T, termination callerTermination) {
	t.Helper()
	fake := newFakeSupervisorPaths(t, "normal", "pueue "+testsupport.FixtureVersion)
	client, err := Bind(termination.context(), fake.executable, fake.configPath, callerInterruptionTestOptions(fake))
	requirePureCallerInterruption(t, err, termination.cause, protocol.ErrBinding)
	if client == nil {
		t.Fatal("Bind discarded its client after an interrupted version probe")
	}
	if closeErr := client.CloseAfterPending(err); closeErr != nil {
		t.Fatalf("close after interrupted probe: %v", closeErr)
	}
	if count := supervisorCommandCount(t, fake, "--version"); count != 0 {
		t.Fatalf("interrupted Bind started %d version probes", count)
	}
}

// savedCallerInterruptionBinding records a saved binding through a successful
// Bind, as a prior observation would.
func savedCallerInterruptionBinding(t *testing.T, fake *fakeSupervisor) supervisorref.SupervisorRef {
	t.Helper()
	setup, err := Bind(t.Context(), fake.executable, fake.configPath, callerInterruptionTestOptions(fake))
	if err != nil {
		if setup != nil {
			// Settle any probe the failed setup still owns before teardown.
			supervisorLeaseTestSettleClient(t, setup, err)
		}
		t.Fatal(err)
	}
	saved := setup.Binding()
	if err = setup.Close(); err != nil {
		t.Fatal(err)
	}
	return saved
}

func requireInterruptedBindSaved(t *testing.T, termination callerTermination) {
	t.Helper()
	fake := newFakeSupervisorPaths(t, "normal", "pueue "+testsupport.FixtureVersion)
	saved := savedCallerInterruptionBinding(t, fake)
	before := supervisorCommandCount(t, fake, "--version")
	client, err := BindSaved(termination.context(), saved, callerInterruptionTestOptions(fake))
	requirePureCallerInterruption(t, err, termination.cause, protocol.ErrBinding)
	if client == nil {
		t.Fatal("BindSaved discarded its client after an interrupted version probe")
	}
	if closeErr := client.CloseAfterPending(err); closeErr != nil {
		t.Fatalf("close after interrupted probe: %v", closeErr)
	}
	if count := supervisorCommandCount(t, fake, "--version"); count != before {
		t.Fatalf("interrupted BindSaved started %d version probes", count-before)
	}
}

// TestSnapshotPreStartCallerInterruptionIsNotUnknownState proves that a status
// command prevented from starting after verification reports the caller's
// interruption rather than an unknown queue observation, for interactive and
// settled observations alike (#220).
func TestSnapshotPreStartCallerInterruptionIsNotUnknownState(t *testing.T) {
	for name, termination := range callerTerminations(t) {
		for _, settle := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s settle %t", name, settle), func(t *testing.T) {
				fake := newFakeSupervisor(t, "normal")
				t.Cleanup(func() {
					if err := fake.client.Close(); err != nil {
						t.Error(err)
					}
				})
				if err := fake.client.verify(t.Context()); err != nil {
					t.Fatal(err)
				}
				before := supervisorCommandCount(t, fake, "status")
				_, err := fake.client.snapshotAfterVerifyCompletion(termination.context(), settle)
				requirePureCallerInterruption(t, err, termination.cause, protocol.ErrUnknown)
				if count := supervisorCommandCount(t, fake, "status"); count != before {
					t.Fatalf("interrupted snapshot (settle %t) started %d status commands", settle, count-before)
				}
			})
		}
	}
}

// TestCallerInterruptionRequiresEndedCallerContext keeps a pure context error
// that did not come from the caller's still-live context attributed to the
// observation that produced it.
func TestCallerInterruptionRequiresEndedCallerContext(t *testing.T) {
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		if commandclass.CallerInterrupted(t.Context(), cause) {
			t.Fatalf("live caller context claimed %v as its interruption", cause)
		}
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if commandclass.CallerInterrupted(ended, errors.Join(context.Canceled, os.ErrPermission)) {
		t.Fatal("a joined concrete fault became a caller interruption")
	}
	if !commandclass.CallerInterrupted(ended, context.Canceled) {
		t.Fatal("the ended caller's pure cancellation was not its interruption")
	}
}

// endsAfterChecks is a caller context that stays live for a fixed number of
// Err checks and then ends with cause. It deterministically places the
// caller's interruption between two pre-start checks of one command, which a
// real cancellation can only reach by racing the command's own goroutine.
type endsAfterChecks struct {
	context.Context
	mu         sync.Mutex
	liveChecks int
	cause      error
	done       chan struct{}
}

func newEndsAfterChecks(parent context.Context, liveChecks int, cause error) *endsAfterChecks {
	return &endsAfterChecks{Context: parent, liveChecks: liveChecks, cause: cause, done: make(chan struct{})}
}

func (c *endsAfterChecks) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.liveChecks > 0 {
		c.liveChecks--
		return nil
	}
	select {
	case <-c.done:
	default:
		close(c.done)
	}
	return c.cause
}

func (c *endsAfterChecks) Done() <-chan struct{} { return c.done }

// closedControlLeaseFile hands the control owner a descriptor that is already
// closed, so preparation cleanup reports an independent close fault.
type closedControlLeaseFile struct{ t *testing.T }

func (l closedControlLeaseFile) DuplicateControlLeaseFiles() ([]*os.File, error) {
	file, err := os.Open(os.DevNull)
	if err != nil {
		l.t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		l.t.Fatal(err)
	}
	return []*os.File{file}, nil
}

// controlOwnerStatusSites names each control-owner pre-start check by the
// number of caller-context checks that pass before it: the command entry
// check, then owner-start validation, then prepared-command consumption.
var controlOwnerStatusSites = map[string]struct {
	liveChecks    int
	ownerAdmitted bool
}{
	"owner start validation":       {liveChecks: 1, ownerAdmitted: false},
	"prepared command consumption": {liveChecks: 2, ownerAdmitted: true},
}

// TestControlOwnerSnapshotPreStartCallerInterruptionIsPure proves that a
// status command the caller's context stopped before its external control
// owner started reports only that interruption, as in-process mode does,
// rather than an operational status fault and unknown queue state (#235).
func TestControlOwnerSnapshotPreStartCallerInterruptionIsPure(t *testing.T) {
	for site, check := range controlOwnerStatusSites {
		for name, cause := range map[string]error{"cancelled": context.Canceled, "expired": context.DeadlineExceeded} {
			for _, settle := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s %s settle %t", site, name, settle), func(t *testing.T) {
					requireControlOwnerPreStartInterruption(t, check.liveChecks, check.ownerAdmitted, cause, settle)
				})
			}
		}
	}
}

func requireControlOwnerPreStartInterruption(t *testing.T, liveChecks int, ownerAdmitted bool, cause error, settle bool) {
	t.Helper()
	fake := newControlOwnerStatusFake(t)
	entries := 0
	fake.client.options.Observer = func(event protocol.CommandEvent) {
		if event.Stage == "entry" {
			entries++
		}
	}
	before := supervisorCommandCount(t, fake, "status")
	ctx := newEndsAfterChecks(context.Background(), liveChecks, cause)
	_, err := fake.client.snapshotAfterVerifyCompletion(ctx, settle)
	requirePureCallerInterruption(t, err, cause, protocol.ErrUnknown)
	if errors.Is(err, commandstatus.ErrStatusOperational) {
		t.Fatalf("error = %v, want no operational status fault", err)
	}
	if (entries == 1) != ownerAdmitted {
		t.Fatalf("owner entry events = %d, want owner admission %t before the interruption", entries, ownerAdmitted)
	}
	if count := supervisorCommandCount(t, fake, "status"); count != before {
		t.Fatalf("interrupted snapshot started %d status commands", count-before)
	}
}

// TestControlOwnerSnapshotPreStartInterruptionKeepsCleanupFault keeps an
// independent preparation cleanup fault, and with it the status attribution,
// when the caller's interruption coincides with it.
func TestControlOwnerSnapshotPreStartInterruptionKeepsCleanupFault(t *testing.T) {
	fake := newControlOwnerStatusFake(t)
	parent := WithControlLease(context.Background(), closedControlLeaseFile{t: t})
	ctx := newEndsAfterChecks(parent, 2, context.Canceled)
	_, err := fake.client.snapshotAfterVerifyCompletion(ctx, false)
	if !errors.Is(err, context.Canceled) || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("error = %v, want the interruption and the cleanup fault", err)
	}
	if prooferr.ContextInterruptionOnly(err) || !errors.Is(err, commandstatus.ErrStatusOperational) || !errors.Is(err, protocol.ErrUnknown) {
		t.Fatalf("error = %v, want the cleanup fault to keep status and unknown attribution", err)
	}
}

// TestStatusCommandStartedContextErrorKeepsOperationalFault keeps a pure
// context error from a command that did start attributed to the status
// observation: only a command that never started is the caller's interruption.
func TestStatusCommandStartedContextErrorKeepsOperationalFault(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	started := CommandResult{Started: true, ExitCode: -1, Err: context.Canceled}
	if err := commandstatus.CommandError(ended, started, context.Canceled); !errors.Is(err, commandstatus.ErrStatusOperational) {
		t.Fatalf("started command error = %v, want an operational status fault", err)
	}
	notStarted := CommandResult{ExitCode: -1, Err: context.Canceled}
	if err := commandstatus.CommandError(ended, notStarted, context.Canceled); errors.Is(err, commandstatus.ErrStatusOperational) {
		t.Fatalf("pre-start interruption = %v, want no operational status fault", err)
	}
	if err := commandstatus.CommandError(t.Context(), notStarted, context.Canceled); !errors.Is(err, commandstatus.ErrStatusOperational) {
		t.Fatalf("live caller's context error = %v, want an operational status fault", err)
	}
}

func newControlOwnerStatusFake(t *testing.T) *fakeSupervisor {
	t.Helper()
	fake := newFakeSupervisor(t, "normal")
	t.Cleanup(func() {
		if err := fake.client.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := fake.client.verify(t.Context()); err != nil {
		t.Fatal(err)
	}
	fake.client.options.ControlOwnerExecutable = ownerpath.Executable(t)
	return fake
}

// runningProbe gates one supervisor command so a test can end the caller's
// context while that command is running, then release it only after the
// observation has returned and the owning client is waiting to close.
type runningProbe struct {
	fake    *fakeSupervisor
	gate    string
	started chan struct{}
	options Options
}

func newRunningProbe(t *testing.T, fake *fakeSupervisor, gateVariable, command string) *runningProbe {
	t.Helper()
	probe := &runningProbe{fake: fake, gate: filepath.Join(filepath.Dir(fake.logPath), "release-"+command), started: make(chan struct{})}
	signal := sync.OnceFunc(func() { close(probe.started) })
	probe.options = callerInterruptionTestOptions(fake)
	probe.options.Environment = append(slices.Clone(fake.environment), gateVariable+"="+probe.gate)
	probe.options.WaitForPendingClose = true
	probe.options.Observer = func(event protocol.CommandEvent) {
		if event.Stage == "started" && slices.Contains(event.Argv, command) {
			signal()
		}
	}
	probe.options.pendingCloseObserver = func() { probe.release(t) }
	return probe
}

func (p *runningProbe) release(t *testing.T) {
	if err := os.WriteFile(p.gate, nil, 0o600); err != nil {
		t.Error(err)
	}
}

type probeOutcome struct {
	client *Client
	err    error
}

// interrupt runs observe with a context it cancels once the gated command
// has started, so the observation detaches from a command still running. Its
// cleanup, registered after the fixture's and so run before it, stops the
// observation, releases the command and hands any pending command to the
// fixture, which joins it before removing its files or retains them.
func (p *runningProbe) interrupt(t *testing.T, observe func(context.Context) (*Client, error)) (context.Context, *Client, error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan probeOutcome, 1)
	var got probeOutcome
	received := false
	receive := func(wait time.Duration) bool {
		if received {
			return true
		}
		select {
		case got = <-done:
			received = true
			p.fake.cleanupPending = transport.PendingFrom(got.err)
			return true
		case <-time.After(wait):
			return false
		}
	}
	t.Cleanup(func() {
		cancel()
		p.release(t)
		if !receive(hanglimit.Duration) {
			p.fake.retain = true
			t.Error("interrupted observation did not return; retaining fixture files its command may still use")
		}
	})
	go func() {
		client, err := observe(ctx)
		done <- probeOutcome{client, err}
	}()
	select {
	case <-p.started:
	case got = <-done:
		received = true
		p.fake.cleanupPending = transport.PendingFrom(got.err)
		t.Fatalf("observation ended before the gated command started: %v", got.err)
	case <-time.After(hanglimit.Duration):
		t.Fatal("gated supervisor command did not start")
	}
	cancel()
	if !receive(hanglimit.Duration) {
		t.Fatal("observation did not return after the caller canceled")
	}
	return ctx, got.client, got.err
}

// Regression (#224): a caller interruption while the saved-binding version
// probe or the runtime status command is running reports the interruption
// once the command has settled and validated cleanly.
func TestReconcileCallerInterruptionAfterRunningProbeSettles(t *testing.T) {
	t.Run("BindSaved version probe", func(t *testing.T) {
		fake := newFakeSupervisorPaths(t, "normal", "pueue "+testsupport.FixtureVersion)
		saved := savedCallerInterruptionBinding(t, fake)
		probe := newRunningProbe(t, fake, "FAKE_VERSION_GATE", "--version")
		ctx, client, err := probe.interrupt(t, func(ctx context.Context) (*Client, error) {
			return BindSaved(ctx, saved, probe.options)
		})
		requireDetachedProbe(t, err, transport.DetachCaller)
		if closeErr := client.CloseAfterPending(err); closeErr != nil {
			t.Fatal(closeErr)
		}
		requirePureCallerInterruption(t, ReconcileCallerInterruption(ctx, err), context.Canceled, protocol.ErrInFlight)
	})
	t.Run("Snapshot status command", func(t *testing.T) {
		fake := newFakeSupervisorPaths(t, "normal", "pueue "+testsupport.FixtureVersion)
		saved := savedCallerInterruptionBinding(t, fake)
		probe := newRunningProbe(t, fake, "FAKE_STATUS_GATE", "status")
		client, err := BindSaved(t.Context(), saved, probe.options)
		if err != nil {
			t.Fatal(errors.Join(err, client.CloseAfterPending(err)))
		}
		ctx, _, err := probe.interrupt(t, func(ctx context.Context) (*Client, error) {
			_, snapshotErr := client.Snapshot(ctx)
			return client, snapshotErr
		})
		requireDetachedProbe(t, err, transport.DetachCaller)
		if !errors.Is(err, protocol.ErrUnknown) {
			t.Fatalf("pending snapshot lost its unknown-observation leaf: %v", err)
		}
		if closeErr := client.CloseAfterPending(err); closeErr != nil {
			t.Fatal(closeErr)
		}
		requirePureCallerInterruption(t, ReconcileCallerInterruption(ctx, err), context.Canceled, protocol.ErrUnknown)
	})
}

// A command that settles with output its validator rejects, or that fails,
// remains evidence. Validator-only faults are joined; ownership is retained.
func TestReconcileCallerInterruptionKeepsSettledProbeFaults(t *testing.T) {
	t.Run("control character in version output", func(t *testing.T) {
		fake := newFakeSupervisorPaths(t, "normal", "pueue "+testsupport.FixtureVersion)
		saved := savedCallerInterruptionBinding(t, fake)
		probe := newRunningProbe(t, fake, "FAKE_VERSION_GATE", "--version")
		probe.options.Environment = append(probe.options.Environment, "FAKE_VERSION=pueue\x01")
		ctx, client, err := probe.interrupt(t, func(ctx context.Context) (*Client, error) {
			return BindSaved(ctx, saved, probe.options)
		})
		requireDetachedProbe(t, err, transport.DetachCaller)
		if closeErr := client.CloseAfterPending(err); closeErr != nil {
			t.Fatal(closeErr)
		}
		reconciled := ReconcileCallerInterruption(ctx, err)
		if prooferr.ContextInterruptionOnly(reconciled) || !errors.Is(reconciled, protocol.ErrInFlight) || !errors.Is(reconciled, protocol.ErrBinding) {
			t.Fatalf("invalid settled version = %v, want retained ownership plus the binding fault", reconciled)
		}
	})
	t.Run("failed status command", func(t *testing.T) {
		fake := newFakeSupervisorPaths(t, "normal", "pueue "+testsupport.FixtureVersion)
		saved := savedCallerInterruptionBinding(t, fake)
		probe := newRunningProbe(t, fake, "FAKE_STATUS_GATE", "status")
		probe.options.Environment = append(probe.options.Environment, "FAKE_READY="+filepath.Join(filepath.Dir(fake.logPath), "never-ready"))
		client, err := BindSaved(t.Context(), saved, probe.options)
		if err != nil {
			t.Fatal(errors.Join(err, client.CloseAfterPending(err)))
		}
		ctx, _, err := probe.interrupt(t, func(ctx context.Context) (*Client, error) {
			_, snapshotErr := client.Snapshot(ctx)
			return client, snapshotErr
		})
		requireDetachedProbe(t, err, transport.DetachCaller)
		if closeErr := client.CloseAfterPending(err); closeErr != nil {
			t.Fatal(closeErr)
		}
		if result, _ := transport.PendingFrom(err).Result(); result.Err == nil {
			t.Fatal("gated status command did not fail as arranged")
		}
		requireRetainedError(t, ReconcileCallerInterruption(ctx, err), err)
	})
}

// requireRetainedError proves reconciliation kept err as the result: it is
// not an interruption, still holds err with its pending ownership, and added
// no validation fault.
func requireRetainedError(t *testing.T, reconciled, err error) {
	t.Helper()
	if prooferr.ContextInterruptionOnly(reconciled) || !errors.Is(reconciled, err) || reconciled.Error() != err.Error() {
		t.Fatalf("reconciled %v to %v, want the original error retained", err, reconciled)
	}
}

func requireDetachedProbe(t *testing.T, err error, reason transport.DetachReason) {
	t.Helper()
	var inFlight *InFlightError
	if !errors.As(err, &inFlight) || inFlight.DetachReason() != reason {
		t.Fatalf("observation error = %v, want an in-flight probe detached with reason %d", err, reason)
	}
}

// detachedProbe builds a real observation of an unfinished command, detached
// by ctx or by an expired bound, then settles the command with result.
func detachedProbe(t *testing.T, ctx context.Context, timeout time.Duration, args []string, status bool, result CommandResult) (*Pending, error) {
	t.Helper()
	pending := transport.NewPending(args, nil)
	if status {
		transport.SetPendingStatusIdentity(pending, supervisorref.SupervisorRef{}, testsupport.FixtureVersion)
	}
	_, err := transport.ObserveCommand(ctx, pending, timeout)
	if transport.PendingFrom(err) != pending {
		t.Fatalf("observation did not detach: %v", err)
	}
	transport.CompletePending(pending, result)
	return pending, err
}

func TestReconcileCallerInterruptionRequiresEveryCondition(t *testing.T) {
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	live := t.Context()
	version := []string{"pueue", "-c", "config", "--version"}
	statusArgs := []string{"pueue", "-c", "config", "status", "--json"}
	cleanVersion := CommandResult{Started: true, Stdout: []byte("pueue " + testsupport.FixtureVersion + "\n")}
	cleanStatus := CommandResult{Started: true, Stdout: queuefixture.StatusPayload(t, map[string]any{}, map[string]any{})}
	callerVersion := func() error {
		_, err := detachedProbe(t, ended, time.Hour, version, false, cleanVersion)
		return err
	}
	callerStatus := func() error {
		_, err := detachedProbe(t, ended, time.Hour, statusArgs, true, cleanStatus)
		return &pendingSnapshotError{cause: err}
	}
	timeoutVersion := func() error {
		_, err := detachedProbe(t, live, 0, version, false, cleanVersion)
		return err
	}
	unsettled := func() error {
		pending := transport.NewPending(version, nil)
		_, err := transport.ObserveCommand(ended, pending, time.Hour)
		t.Cleanup(func() { transport.CompletePending(pending, cleanVersion) })
		return err
	}
	for _, test := range []struct {
		name  string
		err   func() error
		clean bool
	}{
		{"caller version", callerVersion, true},
		{"caller status in snapshot wrapper", callerStatus, true},
		{"caller version joined with caller status", func() error { return errors.Join(callerVersion(), callerStatus()) }, true},
		{"joined bare caller context", func() error { return errors.Join(callerVersion(), context.Canceled) }, true},
		{"observation timeout", timeoutVersion, false},
		// The #225 race: the bound detached first and the caller ended later.
		// The recorded reason, not a later context sample, decides.
		{"timeout then caller ended", func() error {
			later, laterCancel := context.WithCancel(live)
			_, err := detachedProbe(t, later, 0, version, false, cleanVersion)
			laterCancel()
			return err
		}, false},
		{"same handle with mixed reasons", func() error {
			pending := transport.NewPending(version, nil)
			_, byCaller := transport.ObserveCommand(ended, pending, time.Hour)
			_, byTimeout := transport.ObserveCommand(live, pending, 0)
			transport.CompletePending(pending, cleanVersion)
			return errors.Join(byCaller, byTimeout)
		}, false},
		{"literal unknown reason", func() error {
			return &InFlightError{Pending: transport.NewCompletedPending(version, cleanVersion)}
		}, false},
		{"unsettled command", unsettled, false},
		{"independent unknown observation", func() error { return errors.Join(callerStatus(), protocol.ErrUnknown) }, false},
		{"bare status without its wrapper", func() error {
			_, err := detachedProbe(t, ended, time.Hour, statusArgs, true, cleanStatus)
			return errors.Join(protocol.ErrUnknown, err)
		}, false},
		{"joined binding fault", func() error { return errors.Join(callerVersion(), protocol.ErrBinding) }, false},
		{"joined permission fault", func() error { return errors.Join(callerVersion(), os.ErrPermission) }, false},
		{"single-unwrap wrapper around a clean probe", func() error {
			return &BootstrapCleanupError{commandErr: callerVersion()}
		}, false},
		{"non-probe command", func() error {
			_, err := detachedProbe(t, ended, time.Hour, []string{"pueue", "add", "x"}, false, CommandResult{Started: true})
			return err
		}, false},
		{"nonzero exit", func() error {
			_, err := detachedProbe(t, ended, time.Hour, version, false, CommandResult{Started: true, ExitCode: 1, Stdout: cleanVersion.Stdout})
			return err
		}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := test.err()
			reconciled := ReconcileCallerInterruption(ended, err)
			if test.clean {
				requirePureCallerInterruption(t, reconciled, context.Canceled, protocol.ErrInFlight)
				return
			}
			requireRetainedError(t, reconciled, err)
		})
	}
	t.Run("live caller context", func(t *testing.T) {
		err := callerVersion()
		requireRetainedError(t, ReconcileCallerInterruption(t.Context(), err), err)
	})
	t.Run("deadline cause", func(t *testing.T) {
		expired, expire := context.WithDeadline(t.Context(), time.Unix(0, 0))
		defer expire()
		_, err := detachedProbe(t, expired, time.Hour, version, false, cleanVersion)
		requirePureCallerInterruption(t, ReconcileCallerInterruption(expired, err), context.DeadlineExceeded, protocol.ErrInFlight)
	})
	t.Run("unusable settled status joins its validation fault", func(t *testing.T) {
		_, detached := detachedProbe(t, ended, time.Hour, statusArgs, true, CommandResult{Started: true, Stdout: []byte("{")})
		err := &pendingSnapshotError{cause: detached}
		reconciled := ReconcileCallerInterruption(ended, err)
		if prooferr.ContextInterruptionOnly(reconciled) || !errors.Is(reconciled, err) || transport.PendingFrom(reconciled) == nil || reconciled.Error() == err.Error() {
			t.Fatalf("unusable status reconciled to %v, want ownership plus its validation fault", reconciled)
		}
	})
	t.Run("invalid settled output joins its validation fault", func(t *testing.T) {
		_, err := detachedProbe(t, ended, time.Hour, version, false, CommandResult{Started: true, Stdout: []byte("\n")})
		reconciled := ReconcileCallerInterruption(ended, err)
		if !errors.Is(reconciled, protocol.ErrBinding) || !errors.Is(reconciled, protocol.ErrInFlight) || transport.PendingFrom(reconciled) == nil {
			t.Fatalf("invalid output reconciled to %v, want ownership plus ErrBinding", reconciled)
		}
	})
}
