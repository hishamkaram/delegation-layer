package pueue

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
)

// errCallCompletedBeforeEntry reports a call that returned before reaching
// the boundary its test was waiting for; the call's exact result stays
// readable on the call.
var errCallCompletedBeforeEntry = errors.New("call completed before entry")

// testCallScope owns the goroutines, contexts and release barriers one test
// starts against a supervisor fixture. Calls share one absolute operation
// cutoff; cleanup has one final deadline that reserves an observation bound
// and is never renewed. Cleanup is registered at construction, so it runs
// before the earlier-registered fixture cleanups: it cancels every context,
// then releases every barrier, then joins every call in start order and
// settles any pending command a call returned. The final deadline is only a
// watchdog: its expiry is reported, but cleanup still waits for each call and
// returned Pending to finish naturally, so no later fixture cleanup can
// remove what they still use.
type testCallScope struct {
	t      *testing.T
	cutoff time.Time
	final  time.Time
	// report records a failure without stopping cleanup; it is t.Error.
	report func(message string)

	cancels  []context.CancelFunc
	releases []func()
	joins    []func()
}

// pendingResult is a call result that may carry a command its call left in
// flight; cleanup waits for that command's natural completion.
type pendingResult interface {
	pendingCommand() *Pending
}

// testCall is one call started by a scope. result is written once before
// done closes, so any number of consumers may read it after done.
type testCall[T pendingResult] struct {
	done   chan struct{}
	result T
}

// lockCallResult is the result of a call that returns only an error.
type lockCallResult struct{ err error }

func (lockCallResult) pendingCommand() *Pending { return nil }

func newTestCallScope(t *testing.T, options Options) *testCallScope {
	t.Helper()
	cutoff := time.Now().Add(PrivateControlTimeout(options))
	scope := &testCallScope{t: t, cutoff: cutoff, final: cutoff.Add(observationBound(options)), report: func(message string) { t.Error(message) }}
	t.Cleanup(scope.cleanup)
	return scope
}

func observationBound(options Options) time.Duration {
	if options.ObservationTimeout > 0 {
		return options.ObservationTimeout
	}
	return DefaultObservationTimeout
}

// context returns a call context bounded by the operation cutoff and
// canceled first during cleanup.
func (s *testCallScope) context() context.Context {
	ctx, _ := s.cancelableContext()
	return ctx
}

// cancelableContext is context for a test that also cancels it itself.
func (s *testCallScope) cancelableContext() (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithDeadline(context.Background(), s.cutoff)
	s.cancels = append(s.cancels, cancel)
	return ctx, cancel
}

// barrier returns a channel closed once by release; cleanup releases it
// after canceling every context.
func (s *testCallScope) barrier() (<-chan struct{}, func()) {
	released := make(chan struct{})
	release := sync.OnceFunc(func() { close(released) })
	s.onRelease(release)
	return released, release
}

// onRelease registers an idempotent fixture release for cleanup.
func (s *testCallScope) onRelease(release func()) {
	s.releases = append(s.releases, release)
}

func (s *testCallScope) cleanup() {
	for _, cancel := range s.cancels {
		cancel()
	}
	for _, release := range s.releases {
		release()
	}
	for _, join := range s.joins {
		join()
	}
}

// startTestCall runs run on its own goroutine under scope's cleanup.
func startTestCall[T pendingResult](s *testCallScope, run func() T) *testCall[T] {
	call := &testCall[T]{done: make(chan struct{})}
	s.joins = append(s.joins, func() {
		if !waitUntil(call.done, s.final) {
			s.report("test call did not join before the cleanup deadline")
			<-call.done
		}
		pending := call.result.pendingCommand()
		if pending == nil {
			return
		}
		if !waitUntil(pending.Done(), s.final) {
			s.report("pending command did not complete before the cleanup deadline")
			<-pending.Done()
		}
	})
	go func() {
		call.result = run()
		close(call.done)
	}()
	return call
}

// waitForEntry waits for entered. It returns errCallCompletedBeforeEntry
// when call completed without entering, or an error at the operation cutoff.
func waitForEntry[T pendingResult](s *testCallScope, entered <-chan struct{}, call *testCall[T]) error {
	timer := time.NewTimer(time.Until(s.cutoff))
	defer timer.Stop()
	select {
	case <-entered:
		return nil
	case <-call.done:
		// A call that entered before completing still entered.
		select {
		case <-entered:
			return nil
		default:
		}
		return fmt.Errorf("%w: %+v", errCallCompletedBeforeEntry, call.result)
	case <-timer.C:
		return errors.New("no entry before the operation cutoff")
	}
}

func awaitEntry[T pendingResult](s *testCallScope, entered <-chan struct{}, call *testCall[T], message string) {
	s.t.Helper()
	if err := waitForEntry(s, entered, call); err != nil {
		s.t.Fatalf("%s: %v", message, err)
	}
}

func awaitCall[T pendingResult](s *testCallScope, call *testCall[T], what string) T {
	s.t.Helper()
	if !waitUntil(call.done, s.cutoff) {
		s.t.Fatalf("%s did not finish before the operation cutoff", what)
	}
	return call.result
}

func awaitLockCall(s *testCallScope, call *testCall[lockCallResult], what string) {
	s.t.Helper()
	if result := awaitCall(s, call, what); result.err != nil {
		s.t.Fatalf("%s: %v", what, result.err)
	}
}

// waitUntil reports whether done closed before the absolute deadline. A
// completion already visible wins over a deadline that has also passed.
func waitUntil(done <-chan struct{}, deadline time.Time) bool {
	select {
	case <-done:
		return true
	default:
	}
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case <-done:
		return true
	case <-timer.C:
		return false
	}
}

// heldScopeResult is a test call result whose returned Pending is chosen by
// the test.
type heldScopeResult struct{ pending *Pending }

func (r heldScopeResult) pendingCommand() *Pending { return r.pending }

// expiredCallScope returns a scope whose final deadline has already passed.
// Its reports are recorded instead of failing the test, so the watchdog
// branch can be observed.
func expiredCallScope(t *testing.T) (*testCallScope, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var reports []string
	report := func(message string) {
		mu.Lock()
		defer mu.Unlock()
		reports = append(reports, message)
	}
	now := time.Now()
	scope := &testCallScope{t: t, cutoff: now, final: now, report: report}
	return scope, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(reports)
	}
}

// runScopeCleanup starts cleanup and returns a channel closed when it ends.
func runScopeCleanup(scope *testCallScope) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		scope.cleanup()
		close(done)
	}()
	return done
}

func closed(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	default:
		return false
	}
}

// TestCallScopeCleanupJoinsCallAfterExpiredDeadline holds a call past the
// expired cleanup deadline. Cleanup reports the expiry but cannot finish
// until the call is released and has finished. Checks before the release
// report without stopping, so the held call is always released.
func TestCallScopeCleanupJoinsCallAfterExpiredDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, reports := expiredCallScope(t)
		release := make(chan struct{})
		call := startTestCall(scope, func() heldScopeResult {
			<-release
			return heldScopeResult{}
		})
		cleanupDone := runScopeCleanup(scope)
		synctest.Wait()
		if got, want := reports(), []string{"test call did not join before the cleanup deadline"}; !slices.Equal(got, want) {
			t.Errorf("expired join reports = %q, want %q", got, want)
		}
		if closed(cleanupDone) {
			t.Error("cleanup finished while its expired call was still held")
		}
		close(release)
		synctest.Wait()
		if !closed(call.done) || !closed(cleanupDone) {
			t.Fatalf("released call joined %t, cleanup finished %t, want both", closed(call.done), closed(cleanupDone))
		}
	})
}

// TestCallScopeCleanupJoinsPendingAfterExpiredDeadline returns a Pending
// that is still unfinished at the expired cleanup deadline. Cleanup reports
// the expiry but cannot finish until that Pending completes. Checks before
// completion report without stopping, so the Pending always completes.
func TestCallScopeCleanupJoinsPendingAfterExpiredDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, reports := expiredCallScope(t)
		pending := transport.NewPending(nil, nil)
		call := startTestCall(scope, func() heldScopeResult { return heldScopeResult{pending: pending} })
		<-call.done
		cleanupDone := runScopeCleanup(scope)
		synctest.Wait()
		if got, want := reports(), []string{"pending command did not complete before the cleanup deadline"}; !slices.Equal(got, want) {
			t.Errorf("expired pending reports = %q, want %q", got, want)
		}
		if closed(cleanupDone) {
			t.Error("cleanup finished while its returned Pending was unfinished")
		}
		transport.CompletePending(pending, CommandResult{ExitCode: 0})
		synctest.Wait()
		if !closed(cleanupDone) {
			t.Fatal("cleanup did not finish after its returned Pending completed")
		}
	})
}

// TestCallScopeCleanupAcceptsCompletedWorkAfterExpiredDeadline runs a call
// that has finished, with and without an already completed Pending, under an
// expired cleanup deadline. Visible completion wins: cleanup reports nothing
// and finishes.
func TestCallScopeCleanupAcceptsCompletedWorkAfterExpiredDeadline(t *testing.T) {
	cases := map[string]*Pending{
		"no pending":        nil,
		"completed pending": transport.NewCompletedPending(nil, CommandResult{ExitCode: 0}),
	}
	for name, pending := range cases {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				scope, reports := expiredCallScope(t)
				call := startTestCall(scope, func() heldScopeResult { return heldScopeResult{pending: pending} })
				<-call.done
				cleanupDone := runScopeCleanup(scope)
				synctest.Wait()
				if got := reports(); len(got) != 0 {
					t.Errorf("completed work reports = %q, want none", got)
				}
				if !closed(cleanupDone) {
					t.Error("cleanup did not finish for completed work")
				}
			})
		})
	}
}
