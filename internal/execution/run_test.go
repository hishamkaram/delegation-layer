package execution

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution/outcome"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/clockfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/runfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/stopfixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/tracefixture"
	"github.com/hishamkaram/delegation-layer/internal/execution/testsupport/userfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestOwnedInvocationExactStdinAndNoRelaunch(t *testing.T) {
	td, permit, plan, brief := runfixture.Task(t, "echo")
	events := &tracefixture.Log{}
	r := Run(td, permit, plan, Options{Hooks: Hooks{Event: events.Add}})
	runfixture.AssertSuccess(t, r)
	if !bytes.Equal(runfixture.Payload(t, td, r.Outcome), brief) {
		t.Fatal("stdin/result bytes changed")
	}
	for _, pair := range [][2]string{{"timer-armed", "start-entry"}, {"start-entry", "started"}, {"started", "parent-fds-closed"}, {"wait-completed", "sealed"}, {"stdout-eof", "sealed"}, {"stderr-eof", "sealed"}, {"stdout-raw-closed", "sealed"}, {"stderr-raw-closed", "sealed"}, {"timer-disarmed", "sealed"}, {"sealed", "published"}} {
		tracefixture.Order(t, events.Snapshot(), pair[0], pair[1])
	}
	_, err := td.PrepareStart(0)
	if !errors.Is(err, task.ErrAlreadyStarted) {
		t.Fatalf("retry gained start authority: %v", err)
	}
	out, cleanup, err := td.Collect(plan.Predicate)
	runfixture.Require(t, errors.Join(cleanup, err))
	if !bytes.Equal(runfixture.Payload(t, td, out), brief) {
		t.Fatal("collection changed result")
	}
	count := 0
	for _, e := range events.Snapshot() {
		if e == "start-entry" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("Start entries=%d", count)
	}
}

// TestInvocationRunsInstalledExecutableAfterPathReplacement replaces the
// retired private-copy guarantee: Start runs the installed file at the
// resolved path, so a replacement completed before Start is what runs.
func TestInvocationRunsInstalledExecutableAfterPathReplacement(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(root, "provider")
	replacement := filepath.Join(root, "replacement")
	for path, output := range map[string]string{original: "original", replacement: "replacement"} {
		if writeErr := os.WriteFile(path, []byte("#!/bin/sh\nprintf '%s\\n' '"+output+"'\n"), 0o700); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	td, permit, plan, _ := runfixture.WithPlan(t, "echo", func(meta *taskmeta.MetaRecord, plan *Plan) {
		meta.ProviderExecutable = original
		plan.Executable = original
		plan.ExecutableSHA256 = ""
		plan.Arguments = nil
	})
	startedPath := ""
	r := Run(td, permit, plan, Options{Hooks: Hooks{Start: func(cmd *exec.Cmd) error {
		if err := os.Rename(replacement, original); err != nil {
			return err
		}
		startedPath = cmd.Path
		return cmd.Start()
	}}})
	runfixture.AssertSuccess(t, r)
	if got := string(runfixture.Payload(t, td, r.Outcome)); got != "replacement\n" || startedPath != original {
		t.Fatalf("installed executable did not run directly: output=%q path=%q", got, startedPath)
	}
}

func TestOwnedCaptureDrainsBothPipesBeyondBackpressure(t *testing.T) {
	td, permit, plan, _ := runfixture.Task(t, "large")
	r := Run(td, permit, plan, Options{})
	runfixture.AssertSuccess(t, r)
	if got := runfixture.Payload(t, td, r.Outcome); !bytes.Equal(got, []byte(strings.Repeat("Ωx", 400000))) {
		t.Fatalf("stdout not exact, got %d bytes", len(got))
	}
	// This is bounded fixture verification, not an unbounded production read.
	errBytes, err := os.ReadFile(filepath.Join(td.Dir, "raw", "stderr"))
	runfixture.Require(t, err)
	if !bytes.Equal(errBytes, []byte(strings.Repeat("late-error-stream\n", 80000))) {
		t.Fatal("stderr truncated or changed")
	}
}

func TestDefiniteStartFailureAndNonzeroExitAreSealedRefusals(t *testing.T) {
	for _, mode := range []string{"start-failed", "nonzero"} {
		t.Run(mode, func(t *testing.T) {
			td, permit, plan, _ := runfixture.Task(t, mode)
			opts := Options{}
			if mode == "start-failed" {
				opts.Hooks.Start = func(*exec.Cmd) error { return os.ErrPermission }
			}
			r := Run(td, permit, plan, opts)
			runfixture.Require(t, errors.Join(r.Error, r.CleanupError, r.ReceiptError, r.StopError))
			if r.Outcome == nil || r.Outcome.Verdict != task.VerdictRejected {
				t.Fatalf("expected sealed refusal: %+v", r)
			}
			want := "provider_exit: 7"
			if mode == "start-failed" {
				want = "start_failed: " + os.ErrPermission.Error()
			}
			if string(runfixture.Payload(t, td, r.Outcome)) != want {
				t.Fatalf("wrong refusal: %q", runfixture.Payload(t, td, r.Outcome))
			}
			_, err := td.PrepareStart(0)
			if !errors.Is(err, task.ErrAlreadyStarted) {
				t.Fatalf("retry: %v", err)
			}
		})
	}
}

func TestWaitAndCaptureInfrastructureFaultsNeverSeal(t *testing.T) {
	for _, mode := range []string{"wait", "wait-nonzero", "capture"} {
		t.Run(mode, func(t *testing.T) {
			helperMode := "echo"
			if mode == "wait-nonzero" {
				helperMode = "nonzero"
			}
			td, permit, plan, _ := runfixture.Task(t, helperMode)
			injected := errors.New("injected infrastructure fault")
			opts := infrastructureFaultOptions(mode, injected)
			r := Run(td, permit, plan, opts)
			if !errors.Is(r.Error, injected) || r.Outcome != nil {
				t.Fatalf("fault manufactured publication: %+v", r)
			}
			inspection, err := td.Inspect()
			runfixture.Require(t, err)
			if inspection.SealExists || inspection.OutcomeExists {
				t.Fatal("infrastructure failure sealed or published")
			}
			_, err = td.PrepareStart(0)
			if !errors.Is(err, task.ErrAlreadyStarted) {
				t.Fatalf("retry: %v", err)
			}
		})
	}
}

func infrastructureFaultOptions(mode string, injected error) Options {
	if mode == "wait" || mode == "wait-nonzero" {
		return Options{Hooks: Hooks{Wait: func(cmd *exec.Cmd) error {
			return errors.Join(cmd.Wait(), injected)
		}}}
	}
	return Options{Hooks: Hooks{Capture: func(name string, w io.Writer, r io.Reader) error {
		_, err := io.Copy(w, r)
		if name == "stdout" {
			return errors.Join(err, injected)
		}
		return err
	}}}
}

func TestExpiredBudgetWithoutStopCapabilityIsReported(t *testing.T) {
	clock := clockfixture.NewManual()
	expired := make(chan struct{})
	opts := Options{Hooks: Hooks{Event: func(name string) {
		if name == "deadline-observed" {
			close(expired)
		}
	}}}
	b, _ := armBudget(clock, time.Second, opts)
	clock.Tick(time.Second)
	<-expired
	b.complete(opts)
	if b.await() == nil {
		t.Fatal("missing enforcement capability was silently ignored")
	}
}

func TestFailedCaptureStillDrainsFiniteChild(t *testing.T) {
	td, permit, plan, _ := runfixture.Task(t, "large")
	injected := errors.New("capture stopped after prefix")
	events := &tracefixture.Log{}
	opts := Options{Hooks: Hooks{Event: events.Add, Capture: func(name string, w io.Writer, r io.Reader) error {
		if name == "stderr" {
			_, err := io.Copy(w, r)
			return err
		}
		_, err := io.CopyN(w, r, 8)
		return errors.Join(err, injected)
	}}}
	r := Run(td, permit, plan, opts)
	if !errors.Is(r.Error, injected) || r.Outcome != nil {
		t.Fatalf("capture fault was lost: %+v", r)
	}
	tracefixture.Order(t, events.Snapshot(), "stdout-drained-after-error", "completion-observed")
	tracefixture.Index(t, events.Snapshot(), "wait-completed")
	inspection, err := td.Inspect()
	runfixture.Require(t, err)
	if inspection.SealExists {
		t.Fatal("failed capture was sealed")
	}
}

// The provider waits for its input to end, and Delegate for an answer that was
// never saved.
func TestLostOutputEndsAnInteractiveConversation(t *testing.T) {
	td, permit, plan, _ := runfixture.WithPlan(t, "echo", func(meta *taskmeta.MetaRecord, _ *Plan) {
		meta.RequestedConfig.Interactive = true
	})
	injected := errors.New("the disk is full")
	done := make(chan outcome.Result, 1)
	go func() {
		done <- Run(td, permit, plan, Options{Interaction: &userfixture.Protocol{}, Hooks: Hooks{Capture: func(name string, w io.Writer, r io.Reader) error {
			if name == "stdout" {
				return injected
			}
			_, err := io.Copy(w, r)
			return err
		}}})
	}()
	select {
	case r := <-done:
		if !errors.Is(r.Error, injected) || r.Outcome != nil {
			t.Fatalf("lost output was not reported: %+v", r)
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("the task waits for output that was lost")
	}
}

type failStartedReceipt struct {
	faultfixture.BaseFaultInjector
	failure error
}

func (f *failStartedReceipt) OnStageWrite(path string, data []byte) (int, error) {
	if filepath.Base(path) == "provider.started.json" {
		return 0, f.failure
	}
	return len(data), nil
}

func TestStartedReceiptFailureRetainsProcessAndPublicationOwnership(t *testing.T) {
	injected := errors.New("started receipt write failed")
	td, permit, plan, brief := runfixture.Task(t, "echo", &failStartedReceipt{failure: injected})
	r := Run(td, permit, plan, Options{})
	runfixture.Require(t, errors.Join(r.Error, r.CleanupError, r.StopError))
	if !errors.Is(r.ReceiptError, injected) {
		t.Fatalf("lost receipt failure: %+v", r)
	}
	if r.Outcome == nil || !bytes.Equal(runfixture.Payload(t, td, r.Outcome), brief) {
		t.Fatal("receipt error abandoned natural capture/publication")
	}
	inspection, err := td.Inspect()
	runfixture.Require(t, err)
	if inspection.StartedExists || !inspection.SealExists || !inspection.OutcomeExists {
		t.Fatalf("wrong independent evidence: %+v", inspection)
	}
}

func TestBudgetCompletionAndExpiryOrder(t *testing.T) {
	for _, expireFirst := range []bool{false, true} {
		t.Run(fmt.Sprint(expireFirst), func(t *testing.T) {
			clock := clockfixture.NewManual()
			called := make(chan struct{}, 1)
			opts := Options{Stopper: stopfixture.Observe(func(context.Context, time.Time) error { called <- struct{}{}; return nil })}
			b, _ := armBudget(clock, time.Second, opts)
			if expireFirst {
				clock.Tick(time.Second)
				select {
				case <-called:
				case <-time.After(hanglimit.Duration):
					t.Fatal("expiry was not observed")
				}
			}
			b.complete(opts)
			if !expireFirst {
				clock.Tick(time.Second)
			}
			runfixture.Require(t, b.await())
			select {
			case <-called:
				t.Fatal("stop after observed completion")
			default:
			}
		})
	}
}

func TestDeadlineObservedWhileStartOperationIsBlocked(t *testing.T) {
	td, permit, plan, _ := runfixture.Task(t, "echo")
	clock := clockfixture.NewManual()
	entered := make(chan struct{})
	release := make(chan struct{})
	waitEntered := make(chan struct{})
	waitRelease := make(chan struct{})
	stopped := make(chan struct{}, 1)
	deadlineObserved := make(chan struct{})
	var observed sync.Once
	events := &tracefixture.Log{}
	opts := Options{Clock: clock, Stopper: stopfixture.Observe(func(context.Context, time.Time) error { stopped <- struct{}{}; return nil }), Hooks: Hooks{Event: func(name string) {
		events.Add(name)
		if name == "deadline-observed" {
			observed.Do(func() { close(deadlineObserved) })
		}
	}, Start: func(cmd *exec.Cmd) error { close(entered); <-release; return cmd.Start() }, Wait: func(cmd *exec.Cmd) error { close(waitEntered); <-waitRelease; return cmd.Wait() }}}
	result := make(chan outcome.Result, 1)
	go func() { result <- Run(td, permit, plan, opts) }()
	<-entered
	clock.Advance(time.Minute)
	clock.Tick(time.Minute)
	select {
	case <-deadlineObserved:
	case <-time.After(hanglimit.Duration):
		t.Fatal("blocked Start disabled deadline observation")
	}
	select {
	case <-stopped:
	case <-time.After(hanglimit.Duration):
		t.Fatal("blocked Start disabled deadline observation")
	}
	close(release)
	<-waitEntered
	close(waitRelease)
	r := <-result
	runfixture.AssertSuccess(t, r)
	tracefixture.Order(t, events.Snapshot(), "deadline-observed", "started")
}

func TestPublicationDoesNotWaitForDelayedStopReply(t *testing.T) {
	td, permit, plan, _ := runfixture.Task(t, "echo")
	clock := clockfixture.NewManual()
	published := make(chan struct{})
	late := errors.New("stop observation ended with reply unknown")
	opts := Options{Clock: clock, Stopper: stopfixture.Observe(func(ctx context.Context, _ time.Time) error {
		<-ctx.Done()
		<-published
		return late
	}), Hooks: Hooks{Start: func(cmd *exec.Cmd) error {
		clock.Tick(time.Minute)
		return cmd.Start()
	}, Event: func(name string) {
		if name == "published" {
			close(published)
		}
	}}}
	r := Run(td, permit, plan, opts)
	runfixture.Require(t, errors.Join(r.Error, r.CleanupError, r.ReceiptError))
	if r.Outcome == nil || r.Outcome.Verdict != task.VerdictCommitted || !errors.Is(r.StopError, late) {
		t.Fatalf("stop observation hid publication: %+v", r)
	}
}
