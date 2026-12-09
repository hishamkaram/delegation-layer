package control

import (
	"context"
	"errors"
	"fmt"
	"os"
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
