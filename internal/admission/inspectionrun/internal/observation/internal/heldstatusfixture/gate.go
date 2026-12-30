package heldstatusfixture

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

// Gate holds the observed status command at its completed stage,
// before the transport completes its Pending, until the test releases it.
type Gate struct {
	entered  chan struct{}
	released chan struct{}
	enter    func()
	release  func()

	mu     sync.Mutex
	stages []string
}

func New() *Gate {
	gate := &Gate{entered: make(chan struct{}), released: make(chan struct{})}
	gate.enter = sync.OnceFunc(func() { close(gate.entered) })
	gate.release = sync.OnceFunc(func() { close(gate.released) })
	return gate
}

func (gate *Gate) observe(event queueprotocol.CommandEvent, before func()) {
	if !slices.Contains(event.Argv, "status") {
		return
	}
	if event.Stage == "completed" && before != nil {
		before()
	}
	gate.mu.Lock()
	gate.stages = append(gate.stages, event.Stage)
	gate.mu.Unlock()
	if event.Stage == "completed" {
		gate.enter()
		<-gate.released
	}
}

func (gate *Gate) observedStages() []string {
	gate.mu.Lock()
	defer gate.mu.Unlock()
	return slices.Clone(gate.stages)
}

// AwaitEntered also selects an already-returned probe so an early failure
// reports its own error instead of waiting for the watchdog.
func (gate *Gate) AwaitEntered(done <-chan Result, watchdog time.Duration) error {
	timer := time.NewTimer(watchdog)
	defer timer.Stop()
	select {
	case <-gate.entered:
		return nil
	case got := <-done:
		return fmt.Errorf("grace probe returned before its status command was held: facts=%s status stages=%v: %w", got.Facts, gate.observedStages(), got.Err)
	case <-timer.C:
		return fmt.Errorf("grace probe did not reach retained completion within %s: status stages=%v", watchdog, gate.observedStages())
	}
}

type Result struct {
	Facts json.RawMessage
	Err   error
}

func (gate *Gate) Release()                 { gate.release() }
func (gate *Gate) Entered() <-chan struct{} { return gate.entered }

// Client registers gate.release after the client, so LIFO cleanup
// releases a held observer before client.Close waits for that command's Pending.
func (gate *Gate) Client(t *testing.T, bound *pueue.Client, logPath string, before func()) *pueue.Client {
	t.Helper()
	client := admissionruntimefixture.NewObservedInspectionTestClient(t, bound, logPath, 10*time.Second, func(event queueprotocol.CommandEvent) {
		gate.observe(event, before)
	})
	t.Cleanup(gate.release)
	return client
}

// heldProbeJoinWatchdog bounds the silent wait for a cancelled probe; it is a
// diagnostic deadline, not permission to continue cleanup without the probe.
const heldProbeJoinWatchdog = 10 * time.Second

// heldProbeOwner is the part of *testing.T that Start uses, so a test
// can drive its cleanup ordering with a recorder.
type heldProbeOwner interface {
	Helper()
	Cleanup(func())
	Error(args ...any)
}

// Start runs probe on its own goroutine. Its cleanup, registered after
// the fixture, cancels the caller and joins the probe before the held command
// is released by the client fixture and the client and journal fixtures close.
// After the watchdog it reports, releases the held status so a probe waiting on
// that command can finish, and still waits for the exact probe to exit.
func (gate *Gate) Start(t heldProbeOwner, cancel func(), probe func() (json.RawMessage, error)) <-chan Result {
	t.Helper()
	done := make(chan Result, 1)
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		facts, err := probe()
		done <- Result{Facts: facts, Err: err}
	}()
	t.Cleanup(func() {
		cancel()
		timer := time.NewTimer(heldProbeJoinWatchdog)
		defer timer.Stop()
		select {
		case <-exited:
			return
		case <-timer.C:
		}
		gate.release()
		t.Error("probe did not return after its caller was cancelled; released its held status and holding cleanup until it exits")
		<-exited
	})
	return done
}

func Await(t *testing.T, done <-chan Result) Result {
	t.Helper()
	timer := time.NewTimer(hanglimit.Duration)
	defer timer.Stop()
	select {
	case got := <-done:
		return got
	case <-timer.C:
		t.Fatal("grace probe did not return after its caller deadline")
		return Result{}
	}
}

// RequireFiniteCleanup leaves a subtest while its status command is
// held, as an assertion failure would, and bounds only the cleanup phase. On
// timeout it releases the observer itself so the red path stays finite.
func RequireFiniteCleanup(t *testing.T, hold func(*testing.T, *Gate)) {
	t.Helper()
	gate := New()
	exiting := make(chan struct{})
	finished := make(chan bool, 1)
	go func() {
		finished <- t.Run("exit while status is held", func(t *testing.T) {
			hold(t, gate)
			// Only registered cleanup may release the observer before client.Close.
			close(exiting)
		})
	}()
	select {
	case <-exiting:
	case passed := <-finished:
		t.Fatalf("subtest ended before holding its status command: passed=%t", passed)
	}
	timer := time.NewTimer(hanglimit.Duration)
	defer timer.Stop()
	select {
	case passed := <-finished:
		if !passed {
			t.Fatal("held-status cleanup failed")
		}
	case <-timer.C:
		gate.release()
		<-finished
		t.Fatal("cleanup closed the client before releasing its held status observer")
	}
}
