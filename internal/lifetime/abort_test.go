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
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// reapKilledChild reaps a child this test killed. Its exit by signal is the
// expected outcome; any other Wait failure is returned.
func reapKilledChild(child OwnedChild) error {
	var exitErr *exec.ExitError
	if err := child.Wait(); err != nil && !errors.As(err, &exitErr) {
		return err
	}
	return nil
}

// startOwnedChild starts a long-lived child and guarantees it is reaped: the
// cleanup kills it by exact identity before its single Wait if a test failed
// before ending it.
func startOwnedChild(t *testing.T) (OwnedChild, processidentity.ProcessRef, <-chan error) {
	t.Helper()
	child, ref := prepareChild(t, bindChild)
	return child, ref, awaitChild(t, child, ref)
}

func prepareChild(t *testing.T, bind childBinder) (OwnedChild, processidentity.ProcessRef) {
	t.Helper()
	cmd := exec.Command("sleep", "20")
	cmd.Dir = t.TempDir()
	child, err := startChild(cmd, (*exec.Cmd).Start, (*exec.Cmd).Wait, bind)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := processwatch.ObserveStartedProcess(cmd.Process.Pid)
	if err != nil {
		t.Fatal(errors.Join(err, child.KillUnwaited(), reapKilledChild(child)))
	}
	return child, ref
}

func awaitChild(t *testing.T, child OwnedChild, ref processidentity.ProcessRef) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	reaped := make(chan struct{})
	go func() {
		done <- child.Wait()
		close(reaped)
	}()
	t.Cleanup(func() {
		// t.Context is already cancelled while cleanup runs.
		if abortErr := child.Abort(context.Background(), ref); abortErr != nil {
			t.Errorf("cleanup abort: %v", abortErr)
		}
		<-reaped
	})
	return done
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
	case <-time.After(hanglimit.Duration):
		t.Fatal("owned child was not killed")
	}
}

func TestAbortOwnedChildKillsExactIdentity(t *testing.T) {
	child, ref, done := startOwnedChild(t)
	if err := child.Abort(t.Context(), ref); err != nil {
		t.Fatal(err)
	}
	requireKilled(t, done)
	// The exited, reaped child is absent: a repeated abort is a no-op.
	if err := child.Abort(t.Context(), ref); err != nil {
		t.Fatalf("abort after exit: %v", err)
	}
	if err := child.KillUnwaited(); !errors.Is(err, scopeerr.ErrUnverifiableLaunch) {
		t.Fatalf("numeric kill after reap = %v", err)
	}
}

func TestAbortOwnedChildIgnoresDifferentIdentity(t *testing.T) {
	child, ref, done := startOwnedChild(t)
	other, err := processwatch.ObserveProcess(ref.PID())
	if err != nil {
		t.Fatal(err)
	}
	stale, err := processidentity.NewProcessRef(other.PID(), other.StartToken()+"0")
	if err != nil {
		t.Fatal(err)
	}
	if err = child.Abort(t.Context(), stale); err != nil {
		t.Fatalf("abort of a different identity: %v", err)
	}
	select {
	case err = <-done:
		t.Fatalf("child with a different identity was signalled: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestKillUnwaitedChildBeforeWait(t *testing.T) {
	// The exact identity is observed first only so that cleanup can end the
	// child even when the kill under test reports success without ending it.
	child, ref := prepareChild(t, bindChild)
	if err := child.KillUnwaited(); err != nil {
		t.Fatal(errors.Join(err, child.Abort(context.Background(), ref), reapKilledChild(child)))
	}
	requireKilled(t, awaitChild(t, child, ref))
}
