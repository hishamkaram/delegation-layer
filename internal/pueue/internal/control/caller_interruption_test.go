package control

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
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
	return countCommand(readInvocations(t, fake.logPath), command)
}

func requirePureCallerInterruption(t *testing.T, err, cause, fault error) {
	t.Helper()
	if !errors.Is(err, cause) || !task.ContextInterruptionOnly(err) || errors.Is(err, fault) {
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
	fake := newFakeSupervisorPaths(t, "normal", "pueue "+FixtureVersion)
	client, err := Bind(termination.context(), fake.executable, fake.configPath, callerInterruptionTestOptions(fake))
	requirePureCallerInterruption(t, err, termination.cause, ErrBinding)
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
func savedCallerInterruptionBinding(t *testing.T, fake *fakeSupervisor) task.SupervisorRef {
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
	fake := newFakeSupervisorPaths(t, "normal", "pueue "+FixtureVersion)
	saved := savedCallerInterruptionBinding(t, fake)
	before := supervisorCommandCount(t, fake, "--version")
	client, err := BindSaved(termination.context(), saved, callerInterruptionTestOptions(fake))
	requirePureCallerInterruption(t, err, termination.cause, ErrBinding)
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
				requirePureCallerInterruption(t, err, termination.cause, ErrUnknown)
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
		if callerInterruption(t.Context(), cause) {
			t.Fatalf("live caller context claimed %v as its interruption", cause)
		}
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if callerInterruption(ended, errors.Join(context.Canceled, os.ErrPermission)) {
		t.Fatal("a joined concrete fault became a caller interruption")
	}
	if !callerInterruption(ended, context.Canceled) {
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
	fake.client.options.Observer = func(event CommandEvent) {
		if event.Stage == "entry" {
			entries++
		}
	}
	before := supervisorCommandCount(t, fake, "status")
	ctx := newEndsAfterChecks(context.Background(), liveChecks, cause)
	_, err := fake.client.snapshotAfterVerifyCompletion(ctx, settle)
	requirePureCallerInterruption(t, err, cause, ErrUnknown)
	if errors.Is(err, ErrStatusOperational) {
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
	if task.ContextInterruptionOnly(err) || !errors.Is(err, ErrStatusOperational) || !errors.Is(err, ErrUnknown) {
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
	if err := statusCommandError(ended, started, context.Canceled); !errors.Is(err, ErrStatusOperational) {
		t.Fatalf("started command error = %v, want an operational status fault", err)
	}
	notStarted := CommandResult{ExitCode: -1, Err: context.Canceled}
	if err := statusCommandError(ended, notStarted, context.Canceled); errors.Is(err, ErrStatusOperational) {
		t.Fatalf("pre-start interruption = %v, want no operational status fault", err)
	}
	if err := statusCommandError(t.Context(), notStarted, context.Canceled); !errors.Is(err, ErrStatusOperational) {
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
	fake.client.options.ControlOwnerExecutable = os.Args[0]
	return fake
}
