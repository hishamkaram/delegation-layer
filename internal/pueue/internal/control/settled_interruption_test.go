package control

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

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
	probe.options.Observer = func(event CommandEvent) {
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
		if !receive(15 * time.Second) {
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
	case <-time.After(10 * time.Second):
		t.Fatal("gated supervisor command did not start")
	}
	cancel()
	if !receive(10 * time.Second) {
		t.Fatal("observation did not return after the caller canceled")
	}
	return ctx, got.client, got.err
}

// Regression (#224): a caller interruption while the saved-binding version
// probe or the runtime status command is running reports the interruption
// once the command has settled and validated cleanly.
func TestReconcileCallerInterruptionAfterRunningProbeSettles(t *testing.T) {
	t.Run("BindSaved version probe", func(t *testing.T) {
		fake := newFakeSupervisorPaths(t, "normal", "pueue "+FixtureVersion)
		saved := savedCallerInterruptionBinding(t, fake)
		probe := newRunningProbe(t, fake, "FAKE_VERSION_GATE", "--version")
		ctx, client, err := probe.interrupt(t, func(ctx context.Context) (*Client, error) {
			return BindSaved(ctx, saved, probe.options)
		})
		requireDetachedProbe(t, err, transport.DetachCaller)
		if closeErr := client.CloseAfterPending(err); closeErr != nil {
			t.Fatal(closeErr)
		}
		requirePureCallerInterruption(t, ReconcileCallerInterruption(ctx, err), context.Canceled, ErrInFlight)
	})
	t.Run("Snapshot status command", func(t *testing.T) {
		fake := newFakeSupervisorPaths(t, "normal", "pueue "+FixtureVersion)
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
		if !errors.Is(err, ErrUnknown) {
			t.Fatalf("pending snapshot lost its unknown-observation leaf: %v", err)
		}
		if closeErr := client.CloseAfterPending(err); closeErr != nil {
			t.Fatal(closeErr)
		}
		requirePureCallerInterruption(t, ReconcileCallerInterruption(ctx, err), context.Canceled, ErrUnknown)
	})
}

// A command that settles with output its validator rejects, or that fails,
// remains evidence. Validator-only faults are joined; ownership is retained.
func TestReconcileCallerInterruptionKeepsSettledProbeFaults(t *testing.T) {
	t.Run("control character in version output", func(t *testing.T) {
		fake := newFakeSupervisorPaths(t, "normal", "pueue "+FixtureVersion)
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
		if task.ContextInterruptionOnly(reconciled) || !errors.Is(reconciled, ErrInFlight) || !errors.Is(reconciled, ErrBinding) {
			t.Fatalf("invalid settled version = %v, want retained ownership plus the binding fault", reconciled)
		}
	})
	t.Run("failed status command", func(t *testing.T) {
		fake := newFakeSupervisorPaths(t, "normal", "pueue "+FixtureVersion)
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
	if task.ContextInterruptionOnly(reconciled) || !errors.Is(reconciled, err) || reconciled.Error() != err.Error() {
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
		transport.SetPendingStatusIdentity(pending, task.SupervisorRef{}, FixtureVersion)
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
	cleanVersion := CommandResult{Started: true, Stdout: []byte("pueue " + FixtureVersion + "\n")}
	cleanStatus := CommandResult{Started: true, Stdout: statusTestPayload(t, map[string]any{}, map[string]any{})}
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
		{"independent unknown observation", func() error { return errors.Join(callerStatus(), ErrUnknown) }, false},
		{"bare status without its wrapper", func() error {
			_, err := detachedProbe(t, ended, time.Hour, statusArgs, true, cleanStatus)
			return errors.Join(ErrUnknown, err)
		}, false},
		{"joined binding fault", func() error { return errors.Join(callerVersion(), ErrBinding) }, false},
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
				requirePureCallerInterruption(t, reconciled, context.Canceled, ErrInFlight)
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
		requirePureCallerInterruption(t, ReconcileCallerInterruption(expired, err), context.DeadlineExceeded, ErrInFlight)
	})
	t.Run("unusable settled status joins its validation fault", func(t *testing.T) {
		_, detached := detachedProbe(t, ended, time.Hour, statusArgs, true, CommandResult{Started: true, Stdout: []byte("{")})
		err := &pendingSnapshotError{cause: detached}
		reconciled := ReconcileCallerInterruption(ended, err)
		if task.ContextInterruptionOnly(reconciled) || !errors.Is(reconciled, err) || transport.PendingFrom(reconciled) == nil || reconciled.Error() == err.Error() {
			t.Fatalf("unusable status reconciled to %v, want ownership plus its validation fault", reconciled)
		}
	})
	t.Run("invalid settled output joins its validation fault", func(t *testing.T) {
		_, err := detachedProbe(t, ended, time.Hour, version, false, CommandResult{Started: true, Stdout: []byte("\n")})
		reconciled := ReconcileCallerInterruption(ended, err)
		if !errors.Is(reconciled, ErrBinding) || !errors.Is(reconciled, ErrInFlight) || transport.PendingFrom(reconciled) == nil {
			t.Fatalf("invalid output reconciled to %v, want ownership plus ErrBinding", reconciled)
		}
	})
}
