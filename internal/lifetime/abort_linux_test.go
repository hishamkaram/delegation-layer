//go:build linux

package lifetime

import (
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/scopeerr"
	"golang.org/x/sys/unix"
)

// Where waitid returns ENOSYS, Go's Wait reaps a PID-mode child without
// ordering the reap after a concurrent signal, so the abort refuses to signal
// rather than risk a reused PID. The child stays alive and the refusal is
// reported as unsupported.
func TestAbortOwnedChildRefusesWithoutWaitidOrdering(t *testing.T) {
	cmd, ref, done := startOwnedChild(t)
	err := abortOwnedChildWith(t.Context(), cmd.Process, ref, func(int) error { return unix.ENOSYS })
	if !errors.Is(err, scopeerr.ErrUnsupported) {
		t.Fatalf("abort without waitid = %v, want unsupported", err)
	}
	select {
	case waitErr := <-done:
		t.Fatalf("child ended after a refused abort: %v", waitErr)
	case <-time.After(200 * time.Millisecond):
	}
	if err = abortOwnedChildWith(t.Context(), cmd.Process, ref, probeChildWaitable); err != nil {
		t.Fatalf("abort with waitid: %v", err)
	}
	requireKilled(t, done)
}

// An already reaped child is not signalled: its PID may already be reused.
func TestAbortOwnedChildSkipsReapedChild(t *testing.T) {
	cmd, ref, done := startOwnedChild(t)
	err := abortOwnedChildWith(t.Context(), cmd.Process, ref, func(int) error { return unix.ECHILD })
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
