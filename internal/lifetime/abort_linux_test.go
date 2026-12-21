//go:build linux

package lifetime

import (
	"errors"
	"os"
	"sync/atomic"
	"testing"
	"time"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"golang.org/x/sys/unix"
)

func firstAbortProbe(t *testing.T, failure error) (OwnedChild, processidentity.ProcessRef, <-chan error) {
	t.Helper()
	var issued atomic.Bool
	child, ref := prepareChild(t, func(process *os.Process, wait func() error) childOperations {
		return bindChildWith(process, wait, func(pid, flags int) error {
			if flags == unix.WNOHANG && !issued.Swap(true) {
				return failure
			}
			return probeChildWaitable(pid, flags)
		})
	})
	return child, ref, awaitChild(t, child, ref)
}

// Where waitid returns ENOSYS, Go's Wait reaps a PID-mode child without
// ordering the reap after a concurrent signal, so the abort refuses to signal
// rather than risk a reused PID. The child stays alive and the refusal is
// reported as unsupported.
func TestAbortOwnedChildRefusesWithoutWaitidOrdering(t *testing.T) {
	child, ref, done := firstAbortProbe(t, unix.ENOSYS)
	err := child.Abort(t.Context(), ref)
	if !errors.Is(err, scopeerr.ErrUnsupported) {
		t.Fatalf("abort without waitid = %v, want unsupported", err)
	}
	select {
	case waitErr := <-done:
		t.Fatalf("child ended after a refused abort: %v", waitErr)
	case <-time.After(200 * time.Millisecond):
	}
	if err = child.Abort(t.Context(), ref); err != nil {
		t.Fatalf("abort with waitid: %v", err)
	}
	requireKilled(t, done)
}

// An already reaped child is not signalled: its PID may already be reused.
func TestAbortOwnedChildSkipsReapedChild(t *testing.T) {
	child, ref, done := firstAbortProbe(t, unix.ECHILD)
	err := child.Abort(t.Context(), ref)
	if err != nil {
		t.Fatalf("abort of a reaped child = %v, want success without a signal", err)
	}
	// A wrongly sent SIGKILL would end the child well within this window.
	select {
	case waitErr := <-done:
		t.Fatalf("child ended though no signal was due: %v", waitErr)
	case <-time.After(200 * time.Millisecond):
	}
}
