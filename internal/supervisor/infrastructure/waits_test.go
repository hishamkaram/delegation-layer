package infrastructure

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	processidentity "github.com/hishamkaram/delegation-layer/internal/lifetime/process"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/waitcustody"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func daemonWaitOwnerFixture(t *testing.T) *daemonWaitOwner {
	t.Helper()
	origin, err := infraorigin.NewOrigin("/fixture", strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	owner, err := newDaemonWaitOwner(origin)
	if err != nil {
		t.Fatal(err)
	}
	return owner
}

func TestDaemonWaitOwnerBindsRootAndCompletionHandle(t *testing.T) {
	waits := daemonWaitOwnerFixture(t)
	first, second := make(chan struct{}), make(chan struct{})
	defer close(first)
	defer close(second)
	if err := waits.RegisterDaemonWait("/other", 42, first); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("foreign root registered: %v", err)
	}
	if err := waits.RegisterDaemonWait("/fixture", 42, nil); !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("nil completion registered: %v", err)
	}
	for _, done := range []<-chan struct{}{first, first, second} {
		if err := waits.RegisterDaemonWait("/fixture", 42, done); err != nil {
			t.Fatal(err)
		}
	}
	if len(waits.active) != 2 {
		t.Fatalf("distinct Waits sharing a reused PID were conflated: %d", len(waits.active))
	}
	if err := waits.RegisterDaemonWait("/fixture", 43, first); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("same handle accepted a different PID: %v", err)
	}
	waits.closeRegistration()
	if err := waits.RegisterDaemonWait("/fixture", 42, first); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("late registration accepted: %v", err)
	}
}

func TestDaemonWaitOwnerJoinsAllHandlesAfterRegistrationCloses(t *testing.T) {
	waits := daemonWaitOwnerFixture(t)
	first, second := make(chan struct{}), make(chan struct{})
	for _, done := range []<-chan struct{}{first, second} {
		if err := waits.RegisterDaemonWait("/fixture", 42, done); err != nil {
			t.Fatal(err)
		}
	}
	if err := waits.join(t.Context()); !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("join before handler drain/registration close succeeded: %v", err)
	}
	waits.closeRegistration()
	close(first)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := waits.join(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("uncompleted Wait was not retained: %v", err)
	}
	if len(waits.active) != 1 {
		t.Fatalf("timed-out join lost pending completion: %d", len(waits.active))
	}
	close(second)
	if err := waits.join(t.Context()); err != nil || len(waits.active) != 0 {
		t.Fatalf("completed join = %v, retained=%d", err, len(waits.active))
	}
}

func TestDaemonWaitOwnerConcurrentRegistrationAndPruning(t *testing.T) {
	waits := daemonWaitOwnerFixture(t)
	completed := make(chan struct{})
	close(completed)
	var workers sync.WaitGroup
	for range 20 {
		workers.Go(func() {
			if err := waits.RegisterDaemonWait("/fixture", 42, completed); err != nil {
				t.Error(err)
			}
		})
	}
	workers.Wait()
	waits.closeRegistration()
	if err := waits.join(t.Context()); err != nil || len(waits.active) != 0 {
		t.Fatalf("completed handles retained: %v, %d", err, len(waits.active))
	}
}

// These controlled futures protect the registry contract only. They are not
// native process births or daemon Wait evidence; canonical Start tests own that.
func daemonBirthFixture(t *testing.T) (*ownerServerFixture, chan struct{}, processidentity.ProcessRef) {
	t.Helper()
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	done := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-done:
		default:
			close(done)
		}
	})
	expected, err := processidentity.NewProcessRef(101, "recorded-birth-one")
	if err != nil {
		t.Fatal(err)
	}
	return f, done, expected
}

func TestDaemonWaitBirthPendingAndCanceledObservationRetainFuture(t *testing.T) {
	f, done, expected := daemonBirthFixture(t)
	w := f.server.waits
	ready := make(chan struct{})
	var reads atomic.Int32
	birth := func() (processidentity.ProcessRef, bool, error) {
		reads.Add(1)
		select {
		case <-ready:
			return expected, true, nil
		default:
			return processidentity.ProcessRef{}, false, nil
		}
	}
	if err := w.RegisterDaemonWaitBirth(f.root, expected.PID(), done, birth); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), hanglimit.Duration)
	defer cancel()
	if err := w.RequireDaemonWaitCustody(ctx, f.root, expected); !errors.Is(err, infraprotocol.ErrOwnerBusy) {
		t.Fatalf("pending birth was awaited or treated as custody: %v", err)
	}
	canceled, cancelObservation := context.WithCancel(t.Context())
	cancelObservation()
	before := reads.Load()
	if err := w.RequireDaemonWaitCustody(canceled, f.root, expected); !errors.Is(err, context.Canceled) || reads.Load() != before {
		t.Fatalf("canceled observer consumed the future: %v", err)
	}
	close(ready)
	if err := w.RequireDaemonWaitCustody(t.Context(), f.root, expected); err != nil {
		t.Fatalf("original observer cancellation left custody permanently unbound: %v", err)
	}
	other, err := processidentity.NewProcessRef(expected.PID(), "recorded-other-birth")
	if err != nil {
		t.Fatal(err)
	}
	if err = w.RequireDaemonWaitCustody(t.Context(), f.root, other); !errors.Is(err, waitcustody.ErrDaemonWaitCustody) {
		t.Fatalf("same PID with a different birth was accepted: %v", err)
	}
	if err = w.RequireDaemonWaitCustody(t.Context(), "/foreign-root", expected); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("foreign root borrowed custody: %v", err)
	}
}

func TestDaemonWaitBirthRegistrationIsExactAndCannotBeRebound(t *testing.T) {
	f, done, expected := daemonBirthFixture(t)
	w := f.server.waits
	birth := func() (processidentity.ProcessRef, bool, error) { return expected, true, nil }
	if err := w.RegisterDaemonWait(f.root, expected.PID(), done); err != nil {
		t.Fatal(err)
	}
	if err := w.RequireDaemonWaitCustody(t.Context(), f.root, expected); !errors.Is(err, waitcustody.ErrDaemonWaitCustody) {
		t.Fatalf("diagnostic PID/completion became birth authority: %v", err)
	}
	if err := w.RegisterDaemonWaitBirth(f.root, expected.PID(), done, birth); err != nil {
		t.Fatal(err)
	}
	if err := w.RegisterDaemonWait(f.root, expected.PID(), done); err != nil {
		t.Fatal(err)
	}
	if err := w.RequireDaemonWaitCustody(t.Context(), f.root, expected); err != nil {
		t.Fatalf("legacy duplicate erased exact birth: %v", err)
	}
	if err := w.RegisterDaemonWaitBirth(f.root, expected.PID()+1, done, birth); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("completion handle rebound to another PID: %v", err)
	}
	if err := w.RegisterDaemonWaitBirth(f.root, expected.PID(), done, birth); !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("existing immutable getter was replaceable: %v", err)
	}
	if err := w.RegisterDaemonWaitBirth(f.root, expected.PID(), done, nil); !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("nil birth getter accepted: %v", err)
	}
	w.closeRegistration()
	if err := w.RequireDaemonWaitCustody(t.Context(), f.root, expected); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("draining registry still granted eligibility: %v", err)
	}
}

func TestDaemonWaitBirthFaultAndCompletionCannotForgetActualWait(t *testing.T) {
	f, done, expected := daemonBirthFixture(t)
	w := f.server.waits
	cause := errors.New("recorded birth observation failure")
	if err := w.RegisterDaemonWaitBirth(f.root, expected.PID(), done, func() (processidentity.ProcessRef, bool, error) { return processidentity.ProcessRef{}, true, cause }); err != nil {
		t.Fatal(err)
	}
	if err := w.RequireDaemonWaitCustody(t.Context(), f.root, expected); !errors.Is(err, cause) || !errors.Is(err, waitcustody.ErrDaemonWaitCustody) {
		t.Fatalf("birth fault disappeared or became custody: %v", err)
	}
	if len(w.active) != 1 {
		t.Fatal("failed observation forgot the actual completion handle")
	}
	close(done)
	if err := w.RequireDaemonWaitCustody(t.Context(), f.root, expected); !errors.Is(err, waitcustody.ErrDaemonWaitCustody) || len(w.active) != 0 {
		t.Fatalf("completed Wait was reused for a live daemon: %v", err)
	}
}

func TestDaemonWaitBirthCannotBeBorrowedFromAnotherOrRetiredRegistry(t *testing.T) {
	f, done, expected := daemonBirthFixture(t)
	w := f.server.waits
	if err := w.RegisterDaemonWaitBirth(f.root, expected.PID(), done, func() (processidentity.ProcessRef, bool, error) { return expected, true, nil }); err != nil {
		t.Fatal(err)
	}
	other, err := newDaemonWaitOwner(w.origin)
	if err != nil {
		t.Fatal(err)
	}
	other.resident = f.entry // Same native boundary, independent empty registry.
	if err = other.RequireDaemonWaitCustody(t.Context(), f.root, expected); !errors.Is(err, waitcustody.ErrDaemonWaitCustody) {
		t.Fatalf("another registry adopted an existing Wait: %v", err)
	}
	path := f.entry.endpoint.Identity().Path
	moved := path + ".displaced"
	if err = os.Rename(path, moved); err != nil {
		t.Fatal(err)
	}
	err = w.RequireDaemonWaitCustody(t.Context(), f.root, expected)
	if restoreErr := os.Rename(moved, path); restoreErr != nil {
		f.retain = true
		t.Fatalf("restore owned endpoint before cleanup: %v", restoreErr)
	}
	if err == nil {
		t.Fatal("displaced publication/socket still granted restart eligibility")
	}
	f.entry.mu.Lock()
	f.entry.closed = true
	f.entry.mu.Unlock()
	err = w.RequireDaemonWaitCustody(t.Context(), f.root, expected)
	f.entry.mu.Lock()
	f.entry.closed = false
	f.entry.mu.Unlock()
	if !errors.Is(err, os.ErrClosed) {
		t.Fatalf("retired serving entry still granted custody: %v", err)
	}
}
