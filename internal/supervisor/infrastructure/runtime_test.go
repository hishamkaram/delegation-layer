package infrastructure

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/instancefile"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraobservation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/observation"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	residentcleanup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/retained"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"golang.org/x/sys/unix"
)

func TestRunOwnerModeDecidesRoutingBeforeDescriptorInspection(t *testing.T) {
	before, beforeErr := unix.FcntlInt(3, unix.F_GETFD, 0)
	for _, test := range []struct {
		args    []string
		handled bool
	}{{[]string{"--ordinary"}, false}, {[]string{"--infrastructure-owner"}, true}, {[]string{"--ordinary", "--infrastructure-owner=invalid"}, true}} {
		handled, err := RunOwnerMode(t.Context(), test.args, nil)
		if handled != test.handled || (test.handled && !errors.Is(err, infraorigin.ErrIdentity)) || (!test.handled && err != nil) {
			t.Fatalf("mode routing: handled=%t err=%v", handled, err)
		}
	}
	after, afterErr := unix.FcntlInt(3, unix.F_GETFD, 0)
	if before != after || !errors.Is(afterErr, beforeErr) {
		t.Fatalf("routing touched inherited descriptor: before=%d/%v after=%d/%v", before, beforeErr, after, afterErr)
	}
}

// This test uses real production journals and native server actors. It does not
// attest a managed-image child birth or daemon shutdown.
func TestOwnerRuntimeJoinsInitialPreparationBeforeClosingBorrowers(t *testing.T) {
	entered := make(chan context.Context, 1)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	liveWait := make(chan struct{})
	var waitOnce sync.Once
	completeWait := func() { waitOnce.Do(func() { close(liveWait) }) }
	f := newOwnerServerFixture(t, &ownerServerTestHost{ensure: func(ctx context.Context, op Operation, _ infralaunch.LaunchContext, _ infraobservation.DaemonStartGuard, waits DaemonWaitOwner) (infradisposition.Disposition, error) {
		if err := waits.RegisterDaemonWait(op.Intent().Inputs.Root, os.Getpid(), liveWait); err != nil {
			return infradisposition.Disposition{}, err
		}
		entered <- ctx
		<-release
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}})
	cancel, done, join := startRuntimeFixture(t, f)
	t.Cleanup(func() { cancel(); unblock(); completeWait(); join() })
	initial := awaitOwnerServerHost(t, entered)
	cancel()
	assertInitialRuntimeBorrower(t, f, initial, done)
	unblock()
	select {
	case <-f.server.drained:
	case <-time.After(hanglimit.Duration):
		t.Fatal("runtime did not drain accepted handlers")
	}
	select {
	case <-done:
		t.Fatal("runtime discarded the daemon's outstanding sole Wait")
	case <-time.After(100 * time.Millisecond):
	}
	awaitServingResourceRelease(t, f.entry, done)
	assertRuntimeInstanceLeaseFree(t, f.root)
	completeWait() // The actual command owner alone reports completion.
	join()
	if f.entry.store != nil || f.entry.journal != nil || f.entry.lease != nil || f.entry.endpoint != nil {
		t.Fatal("runtime retained borrowers after handlers and actual Wait settled")
	}
}

func assertInitialRuntimeBorrower(t *testing.T, f *ownerServerFixture, initial context.Context, done <-chan struct{}) {
	t.Helper()
	if err := initial.Err(); err != nil {
		t.Fatalf("lifetime cancellation changed initial startup deadline: %v", err)
	}
	if err := f.entry.validateResident(initial); err != nil {
		t.Fatalf("runtime closed initial borrow: %v", err)
	}
	select {
	case <-done:
		t.Fatal("runtime returned before initial preparation completion")
	default:
	}
}

func assertRuntimeInstanceLeaseFree(t *testing.T, root string) {
	t.Helper()
	lease, acquired, err := TryAcquireLease(t.Context(), filepath.Join(root, instancefile.Name))
	if lease != nil {
		defer func() {
			if closeErr := lease.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}()
	}
	if err != nil || !acquired {
		t.Fatalf("settled serving role kept the instance lease while waiting: acquired=%t error=%v", acquired, err)
	}
}

func awaitServingResourceRelease(t *testing.T, entry *ownedResidentEntry, exited <-chan struct{}) {
	t.Helper()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	deadline := time.NewTimer(hanglimit.Duration)
	defer deadline.Stop()
	for {
		entry.mu.Lock()
		released := entry.endpoint == nil && entry.lease == nil && entry.journal == nil && entry.store == nil
		entry.mu.Unlock()
		if released {
			return
		}
		select {
		case <-exited:
			t.Fatal("resident exited with an outstanding daemon Wait")
		case <-deadline.C:
			t.Fatal("wait-only stage retained serving resources")
		case <-ticker.C:
		}
	}
}

func TestOwnerRuntimeDrainsAcceptedHandlerAndPreservesCleanupFault(t *testing.T) {
	var calls atomic.Int32
	initial := make(chan context.Context, 1)
	accepted := make(chan context.Context, 1)
	release := make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	f := newOwnerServerFixture(t, &ownerServerTestHost{ensure: func(ctx context.Context, _ Operation, _ infralaunch.LaunchContext, _ infraobservation.DaemonStartGuard, _ DaemonWaitOwner) (infradisposition.Disposition, error) {
		if calls.Add(1) == 1 {
			initial <- ctx
		} else {
			accepted <- ctx
			<-release
		}
		return infradisposition.Disposition{Kind: infradisposition.DispositionWarmReuse}, nil
	}})
	fault := errors.New("native connection cleanup fault after actual close")
	f.server.closeConnection = func(connection *net.UnixConn) error { return errors.Join(connection.Close(), fault) }
	cancel, done, join := startRuntimeFixture(t, f)
	t.Cleanup(func() { cancel(); unblock(); join() })
	awaitOwnerServerHost(t, initial)
	connection := f.dial(t)
	if err := ownerframe.WriteOwnerFrame(connection, f.request(t, ownerframe.OwnerEnsureOwn)); err != nil {
		t.Fatal(err)
	}
	operation := awaitOwnerServerHost(t, accepted)
	cancel()
	if err := operation.Err(); err != nil {
		t.Fatalf("runtime canceled accepted handler: %v", err)
	}
	if err := f.entry.validateResident(t.Context()); err != nil {
		t.Fatalf("runtime closed handler borrow: %v", err)
	}
	select {
	case <-done:
		t.Fatal("runtime returned before accepted handler completion")
	default:
	}
	unblock()
	if reply := readServerReply(t, connection); reply.Code != ownerframe.OwnerOK {
		t.Fatalf("accepted reply lost: %s", reply.Code)
	}
	join()
	if f.entry.closeErr != nil || f.entry.store != nil {
		t.Fatal("cleanup diagnostic prevented actual entry closure")
	}
	if !errors.Is(f.expectedCleanupFault, fault) {
		t.Fatal("runtime erased retained connection cleanup fault")
	}
}

func startRuntimeFixture(t *testing.T, f *ownerServerFixture) (context.CancelFunc, <-chan struct{}, func()) {
	return startRuntimeFixtureExpecting(t, f, context.Canceled)
}

func startRuntimeFixtureExpecting(t *testing.T, f *ownerServerFixture, expected error) (context.CancelFunc, <-chan struct{}, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	var result error
	go func() { result = runResidentServer(ctx, f.server); close(done) }()
	var once sync.Once
	join := func() {
		once.Do(func() {
			select {
			case <-done:
				if !errors.Is(result, expected) {
					t.Errorf("runtime lost expected error %v: %v", expected, result)
				}
				f.expectedCleanupFault = result
				// Runtime already drained and closed this listener; its own cleanup
				// must not ask the fixture to wake that disposed native descriptor.
				f.server = nil
			case <-time.After(hanglimit.Duration):
				f.retain = true
				t.Error("runtime completion owners did not join")
			}
		})
	}
	return cancel, done, join
}

func TestOwnerRuntimeRetainsActualEntryOnIncompleteNativeCleanup(t *testing.T) {
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	if err := f.server.stopAcceptAndDrain(t.Context()); err != nil {
		t.Fatal(err)
	}
	f.server = nil // Already drained; endpoint cleanup can now close its listener.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	cause := errors.New("preparation failed before disposal")
	err := closeResidentEntry(ctx, f.entry, cause)
	var retained *residentEntryCleanupError
	if !errors.As(err, &retained) || retained.entry != f.entry || !errors.Is(err, context.Canceled) || !errors.Is(err, cause) {
		t.Fatalf("native cleanup lost actual partial entry: %v", err)
	}
	if retained.entry.endpoint == nil || retained.entry.lease == nil || retained.entry.journal == nil || retained.entry.store == nil {
		t.Fatal("incomplete endpoint cleanup released its native dependencies")
	}
	if _, pinErr := retained.entry.store.PinRootContext(t.Context()); pinErr != nil {
		t.Fatalf("retained Store was closed: %v", pinErr)
	}
	// Stop admission was already drained above. Dispose the retryable canceled
	// endpoint cleanup through its canonical owner before fixture cleanup runs.
	if cleanupErr := closeResidentEntry(t.Context(), retained.entry, nil); cleanupErr != nil {
		t.Fatal(cleanupErr)
	}
	f.server = nil
}

// This completion port has no native actor. The fixture supplies the real
// journal, instance lease and endpoint whose disposal it must order.
type residentCompletionFixtureError struct {
	done    chan struct{}
	entered chan struct{}
	once    sync.Once
	err     error
	pending bool
}

func (*residentCompletionFixtureError) Error() string           { return "owned resident completion" }
func (*residentCompletionFixtureError) RetainsResidentCleanup() {}
func (c *residentCompletionFixtureError) CleanupDone() <-chan struct{} {
	if c.entered != nil {
		c.once.Do(func() { close(c.entered) })
	}
	return c.done
}
func (c *residentCompletionFixtureError) CleanupErr() error    { return c.err }
func (c *residentCompletionFixtureError) CleanupPending() bool { return c.pending }

func TestResidentRuntimeJoinsCompletionBeforeEntryDisposal(t *testing.T) {
	f, waits := newDrainedResidentFixture(t)
	completion := &residentCompletionFixtureError{done: make(chan struct{}), entered: make(chan struct{})}
	var release sync.Once
	finished := make(chan struct{})
	var resultErr error
	t.Cleanup(func() {
		release.Do(func() { close(completion.done) })
		awaitResidentFixture(t, finished)
	})
	go func() {
		defer close(finished)
		resultErr = finishResidentRuntime(t.Context(), f.entry, waits, completion)
	}()
	select {
	case <-completion.entered:
	case <-finished:
		t.Fatal("runtime disposed of the entry without joining owned cleanup")
	case <-time.After(hanglimit.Duration):
		t.Fatal("runtime did not observe the owned completion")
	}
	f.entry.mu.Lock()
	closed, lease := f.entry.closed, f.entry.lease
	f.entry.mu.Unlock()
	if closed || lease == nil {
		t.Fatal("unfinished cleanup released the actual resident entry")
	}
	if err := lease.WithHeld(t.Context(), func() error { return nil }); err != nil {
		t.Fatalf("unfinished cleanup lost the native instance lease: %v", err)
	}
	lateFault := errors.New("late cleanup fault")
	completion.err = lateFault
	release.Do(func() { close(completion.done) })
	awaitResidentFixture(t, finished)
	if !errors.Is(resultErr, lateFault) || !f.entry.closed || f.entry.lease != nil {
		t.Fatalf("runtime lost the late fault or failed final disposal: %v", resultErr)
	}
}

func TestResidentRuntimeCompletedAttemptRetainsUnclosedResources(t *testing.T) {
	f, waits := newDrainedResidentFixture(t)
	done := make(chan struct{})
	close(done)
	fault := errors.New("owned guard release failed")
	completion := &residentCompletionFixtureError{done: done, err: fault, pending: true}
	err := finishResidentRuntime(t.Context(), f.entry, waits, completion)
	var retained *residentEntryCleanupError
	if !errors.Is(err, fault) || !errors.As(err, &retained) || retained.entry != f.entry || f.entry.closed || f.entry.lease == nil {
		t.Fatalf("completed attempt released remaining actual resources: %v", err)
	}
}

func TestResidentRuntimeReleasedHandlesStillReportReleaseFault(t *testing.T) {
	f, waits := newDrainedResidentFixture(t)
	done := make(chan struct{})
	close(done)
	fault := errors.New("native release reported failure after retiring its Go handle")
	err := finishResidentRuntime(t.Context(), f.entry, waits, &residentCompletionFixtureError{done: done, err: fault})
	if !errors.Is(err, fault) || !f.entry.closed || f.entry.lease != nil {
		t.Fatalf("retired handles erased the release fault or blocked owned disposal: %v", err)
	}
}

func TestResidentRuntimeCanceledJoinRetainsEntry(t *testing.T) {
	f, waits := newDrainedResidentFixture(t)
	done := make(chan struct{})
	defer close(done)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := finishResidentRuntime(ctx, f.entry, waits, &residentCompletionFixtureError{done: done})
	if !errors.Is(err, context.Canceled) || f.entry.closed || f.entry.lease == nil {
		t.Fatalf("canceled observation disposed of live resident resources: %v", err)
	}
}

func TestResidentRuntimeInvalidCompletionRetainsEntry(t *testing.T) {
	for _, cause := range []error{&residentCompletionFixtureError{}, (*residentCompletionFixtureError)(nil)} {
		f, waits := newDrainedResidentFixture(t)
		err := finishResidentRuntime(t.Context(), f.entry, waits, cause)
		if !errors.Is(err, infraorigin.ErrIdentity) || f.entry.closed || f.entry.lease == nil {
			t.Fatalf("invalid cleanup completion granted entry disposal: %v", err)
		}
	}
}

func TestResidentCleanupNestedCompletionCannotAuthorizeOuterMarker(t *testing.T) {
	done := make(chan struct{})
	close(done)
	inner := &residentCompletionFixtureError{done: done}
	outer := &retainedPreparationTestError{cause: inner}
	owners, err := residentcleanup.Completions(outer)
	if !errors.Is(err, infraorigin.ErrIdentity) {
		t.Fatalf("inner completion authorized unknown outer resources: %v", err)
	}
	if len(owners) != 1 || owners[0] != inner {
		t.Fatal("invalid outer marker hid the independently owned inner completion")
	}
}

func awaitResidentFixture(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(hanglimit.Duration):
		t.Fatal("owned resident completion did not join")
	}
}

// After a verified drain, this test owns entry disposal. The server borrowed
// its listener and must not touch it again after the entry closes it.
func newDrainedResidentFixture(t *testing.T) (*ownerServerFixture, *daemonWaitOwner) {
	t.Helper()
	f := newOwnerServerFixture(t, &ownerServerTestHost{})
	waits := f.server.waits
	if err := f.server.stopAcceptAndDrain(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-f.server.drained:
		f.server = nil
	default:
		t.Fatal("resident fixture has not drained")
	}
	return f, waits
}
