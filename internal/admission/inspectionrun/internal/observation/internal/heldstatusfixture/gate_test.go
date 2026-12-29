package heldstatusfixture

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func TestHeldProbeCleanupHoldsResourcesUntilProbeExits(t *testing.T) {
	owner := newCleanupRecorder()
	gate := New()
	var probeReturned atomic.Bool
	resourceSawProbeReturned := make(chan bool, 1)
	// Registered before the probe, so it runs after the probe cleanup, like the
	// client and journal fixture cleanups.
	owner.Cleanup(func() { resourceSawProbeReturned <- probeReturned.Load() })
	held := make(chan struct{})
	releaseProbe := sync.OnceFunc(func() { close(held) })
	cancelled := make(chan struct{})
	gate.Start(owner, sync.OnceFunc(func() { close(cancelled) }), func() (json.RawMessage, error) {
		// Ignores cancellation and the status gate, forcing the join watchdog.
		<-held
		probeReturned.Store(true)
		return nil, context.Canceled
	})
	cleaned := make(chan struct{})
	go func() {
		defer close(cleaned)
		owner.runCleanups()
	}()
	t.Cleanup(func() {
		releaseProbe()
		<-cleaned
	})

	reportTimer := time.NewTimer(heldProbeJoinWatchdog + hanglimit.Duration)
	defer reportTimer.Stop()
	select {
	case <-owner.reported:
	case <-reportTimer.C:
		t.Fatal("probe cleanup never reported its join watchdog")
	}
	// Green ordering is proven by probeReturned below; this window only gives
	// an unjoined cleanup the chance to advance while the probe is still held.
	settle := time.NewTimer(time.Second)
	defer settle.Stop()
	select {
	case sawReturned := <-resourceSawProbeReturned:
		t.Fatalf("resource cleanup advanced while the probe was still held: probe returned=%t", sawReturned)
	case <-settle.C:
	}
	assertClosed(t, cancelled, "probe cleanup reached its watchdog without cancelling the caller")
	assertClosed(t, gate.released, "probe cleanup did not release the held status after its watchdog")
	releaseProbe()
	joinTimer := time.NewTimer(hanglimit.Duration)
	defer joinTimer.Stop()
	select {
	case sawReturned := <-resourceSawProbeReturned:
		if !sawReturned {
			t.Fatal("resource cleanup ran before the probe exited")
		}
	case <-joinTimer.C:
		t.Fatal("resource cleanup did not advance after the probe exited")
	}
	if errs := owner.reportedErrors(); len(errs) != 1 || !strings.Contains(errs[0], "probe did not return") {
		t.Fatalf("join watchdog diagnostics=%q", errs)
	}
}

func assertClosed(t *testing.T, signal <-chan struct{}, message string) {
	t.Helper()
	select {
	case <-signal:
	default:
		t.Fatal(message)
	}
}

// cleanupRecorder implements heldProbeOwner. The test runs the recorded
// cleanups itself in testing's LIFO order and observes reported errors.
type cleanupRecorder struct {
	reported chan struct{}
	report   func()

	mu       sync.Mutex
	cleanups []func()
	errors   []string
}

func newCleanupRecorder() *cleanupRecorder {
	recorder := &cleanupRecorder{reported: make(chan struct{})}
	recorder.report = sync.OnceFunc(func() { close(recorder.reported) })
	return recorder
}

func (recorder *cleanupRecorder) Helper() {}

func (recorder *cleanupRecorder) Cleanup(cleanup func()) {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	recorder.cleanups = append(recorder.cleanups, cleanup)
}

func (recorder *cleanupRecorder) Error(args ...any) {
	recorder.mu.Lock()
	recorder.errors = append(recorder.errors, fmt.Sprint(args...))
	recorder.mu.Unlock()
	recorder.report()
}

func (recorder *cleanupRecorder) runCleanups() {
	recorder.mu.Lock()
	cleanups := slices.Clone(recorder.cleanups)
	recorder.mu.Unlock()
	for _, cleanup := range slices.Backward(cleanups) {
		cleanup()
	}
}

func (recorder *cleanupRecorder) reportedErrors() []string {
	recorder.mu.Lock()
	defer recorder.mu.Unlock()
	return slices.Clone(recorder.errors)
}
