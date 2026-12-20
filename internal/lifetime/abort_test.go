//go:build linux || darwin

package lifetime

import (
	"context"
	"errors"
	"os/exec"
	"syscall"
	"testing"
	"time"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
)

// reapKilledChild reaps a child this test killed. Its exit by signal is the
// expected outcome; any other Wait failure is returned.
func reapKilledChild(cmd *exec.Cmd) error {
	var exitErr *exec.ExitError
	if err := cmd.Wait(); err != nil && !errors.As(err, &exitErr) {
		return err
	}
	return nil
}

// startOwnedChild starts a long-lived child and guarantees it is reaped: the
// cleanup kills it by exact identity before its single Wait if a test failed
// before ending it.
func startOwnedChild(t *testing.T) (*exec.Cmd, processidentity.ProcessRef, <-chan error) {
	t.Helper()
	cmd := exec.Command("sleep", "300")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ref, err := processwatch.ObserveStartedProcess(cmd.Process.Pid)
	if err != nil {
		t.Fatal(errors.Join(err, KillUnwaitedChild(cmd.Process.Pid), reapKilledChild(cmd)))
	}
	done := make(chan error, 1)
	reaped := make(chan struct{})
	go func() {
		done <- cmd.Wait()
		close(reaped)
	}()
	t.Cleanup(func() {
		// t.Context is already cancelled while cleanup runs.
		if abortErr := AbortOwnedChild(context.Background(), cmd.Process, ref); abortErr != nil {
			t.Errorf("cleanup abort: %v", abortErr)
		}
		<-reaped
	})
	return cmd, ref, done
}

func requireKilled(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("child Wait = %v, want a signalled exit", err)
		}
		status, ok := exitErr.Sys().(syscall.WaitStatus)
		if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
			t.Fatalf("child Wait = %v, want SIGKILL", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("owned child was not killed")
	}
}

func TestAbortOwnedChildKillsExactIdentity(t *testing.T) {
	cmd, ref, done := startOwnedChild(t)
	if err := AbortOwnedChild(t.Context(), cmd.Process, ref); err != nil {
		t.Fatal(err)
	}
	requireKilled(t, done)
	// The exited, reaped child is absent: a repeated abort is a no-op.
	if err := AbortOwnedChild(t.Context(), cmd.Process, ref); err != nil {
		t.Fatalf("abort after exit: %v", err)
	}
}

func TestAbortOwnedChildIgnoresDifferentIdentity(t *testing.T) {
	cmd, ref, done := startOwnedChild(t)
	other, err := processwatch.ObserveProcess(ref.PID())
	if err != nil {
		t.Fatal(err)
	}
	stale, err := processidentity.NewProcessRef(other.PID(), other.StartToken()+"0")
	if err != nil {
		t.Fatal(err)
	}
	if err = AbortOwnedChild(t.Context(), cmd.Process, stale); err != nil {
		t.Fatalf("abort of a different identity: %v", err)
	}
	select {
	case err = <-done:
		t.Fatalf("child with a different identity was signalled: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestKillUnwaitedChildBeforeWait(t *testing.T) {
	cmd := exec.Command("sleep", "300")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// The exact identity is observed first only so that cleanup can end the
	// child even when the kill under test reports success without ending it.
	ref, err := processwatch.ObserveStartedProcess(cmd.Process.Pid)
	if err != nil {
		t.Fatal(errors.Join(err, KillUnwaitedChild(cmd.Process.Pid), reapKilledChild(cmd)))
	}
	if err = KillUnwaitedChild(cmd.Process.Pid); err != nil {
		t.Fatal(errors.Join(err, AbortOwnedChild(context.Background(), cmd.Process, ref), reapKilledChild(cmd)))
	}
	done := make(chan error, 1)
	reaped := make(chan struct{})
	go func() {
		done <- cmd.Wait()
		close(reaped)
	}()
	t.Cleanup(func() {
		if abortErr := AbortOwnedChild(context.Background(), cmd.Process, ref); abortErr != nil {
			t.Errorf("cleanup abort: %v", abortErr)
		}
		<-reaped
	})
	requireKilled(t, done)
}
