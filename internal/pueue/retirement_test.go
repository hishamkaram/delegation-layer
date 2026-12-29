package pueue

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/fixturepath"
	"github.com/hishamkaram/delegation-layer/internal/pueue/internal/transport"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"golang.org/x/sys/unix"
)

type bootstrapCleanupFixture struct {
	path    string
	lock    *bootstrapLock
	owner   *BootstrapCleanupError
	handles []*Pending
}

func newBootstrapCleanupFixture(t *testing.T) *bootstrapCleanupFixture {
	t.Helper()
	dir, permitRemoval := fixturepath.Retained(t, "delegate-bootstrap-cleanup-")
	base := dir.Path()
	fixture := &bootstrapCleanupFixture{}
	t.Cleanup(func() {
		for _, handle := range fixture.handles {
			transport.CompletePending(handle, CommandResult{})
		}
		if fixture.owner != nil {
			awaitBootstrapCleanup(t, fixture.owner)
			// Command faults are asserted by the test. A release fault prevents
			// claiming native closure even after the Go handle is retired.
			if closeErr := fixture.owner.Close(); closeErr != nil && (fixture.owner.CleanupPending() || !errors.Is(errors.Unwrap(fixture.owner), protocol.ErrInFlight)) {
				t.Errorf("unresolved bootstrap cleanup: %v", closeErr)
				return
			}
		}
		if releaseErr := closeBootstrapLock(fixture.lock); releaseErr != nil {
			t.Error(releaseErr)
			return
		}
		if fixture.owner != nil && fixture.owner.CleanupPending() {
			t.Errorf("retained bootstrap fixture at %s", base)
			return
		}
		permitRemoval()
	})
	fixture.path = filepath.Join(base, "bootstrap.lock")
	var err error
	fixture.lock, err = acquireBootstrapLock(t.Context(), fixture.path)
	if err != nil {
		t.Fatal(err)
	}
	return fixture
}

func (f *bootstrapCleanupFixture) pending() *Pending {
	handle := transport.NewPending(nil, nil)
	f.handles = append(f.handles, handle)
	return handle
}

func (f *bootstrapCleanupFixture) assertLocked(t *testing.T) {
	t.Helper()
	lock, err := acquireExistingSupervisorLock(t.Context(), f.path, unix.LOCK_EX|unix.LOCK_NB)
	if closeErr := closeBootstrapLock(lock); closeErr != nil {
		t.Fatal(closeErr)
	}
	if !errors.Is(err, errSupervisorLockBusy) {
		t.Fatalf("bootstrap native lock was not retained: %v", err)
	}
}

func (f *bootstrapCleanupFixture) assertReleased(t *testing.T) {
	t.Helper()
	lock, err := acquireExistingSupervisorLock(t.Context(), f.path, unix.LOCK_EX|unix.LOCK_NB)
	if err = errors.Join(err, closeBootstrapLock(lock)); err != nil {
		t.Fatalf("bootstrap native lock remains held: %v", err)
	}
}

func awaitBootstrapCleanup(t *testing.T, owner *BootstrapCleanupError) {
	t.Helper()
	select {
	case <-owner.Done():
	case <-time.After(hanglimit.Duration):
		t.Fatal("bootstrap natural cleanup did not complete")
	}
}

func TestBootstrapCleanupSettledResultsReturnedSynchronously(t *testing.T) {
	firstErr := errors.New("first completed command")
	secondErr := errors.New("second completed command")
	first := transport.NewCompletedPending(nil, CommandResult{Err: firstErr})
	second := transport.NewCompletedPending(nil, CommandResult{Err: secondErr})
	resultErr := errors.Join(&InFlightError{Pending: first}, &InFlightError{Pending: second})
	var lock *bootstrapLock
	finishPrivateBootstrap(&lock, &resultErr)
	var owner *BootstrapCleanupError
	if !errors.As(resultErr, &owner) {
		t.Fatal("settled diagnostics lost their cleanup owner")
	}
	if !errors.Is(resultErr, protocol.ErrInFlight) {
		t.Fatal("settled completion changed the original uncertainty classification")
	}
	for _, want := range []error{firstErr, secondErr} {
		if !errors.Is(owner.Err(), want) {
			t.Errorf("synchronous diagnostics lost %v: %v", want, owner.Err())
		}
	}
	if errors.Is(resultErr, firstErr) || errors.Is(resultErr, secondErr) || owner.CleanupPending() {
		t.Fatal("settled diagnostics changed the callback fault graph or retained custody")
	}
}

func TestBootstrapCleanupSettledCloseFaultReturnedSynchronously(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "bootstrap")
	if err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	lock := &bootstrapLock{file: file}
	resultErr := error(&InFlightError{Pending: transport.NewCompletedPending(nil, CommandResult{})})
	finishPrivateBootstrap(&lock, &resultErr)
	if !errors.Is(resultErr, os.ErrClosed) {
		t.Fatalf("settled bootstrap close fault was deferred or lost: %v", resultErr)
	}
	var owner *BootstrapCleanupError
	if !errors.As(resultErr, &owner) || owner.CleanupPending() {
		t.Fatal("failed synchronous close was not recorded as a retired Go handle")
	}
	select {
	case <-owner.Done():
	default:
		t.Fatal("settled cleanup was deferred")
	}
	if !errors.Is(owner.Close(), os.ErrClosed) {
		t.Fatal("cleanup status lost synchronous close fault")
	}
}

func TestBootstrapCleanupSettledNativeLockClosesBeforeReturn(t *testing.T) {
	fixture := newBootstrapCleanupFixture(t)
	pending := fixture.pending()
	transport.CompletePending(pending, CommandResult{})
	resultErr := error(&InFlightError{Pending: pending})
	finishPrivateBootstrap(&fixture.lock, &resultErr)
	fixture.assertReleased(t)
	if errors.As(resultErr, &fixture.owner) {
		t.Fatal("settled successful native release unnecessarily retained an owner")
	}
}

func TestBootstrapCleanupOwnerRetainsNativeLockAndPendingGraph(t *testing.T) {
	fixture := newBootstrapCleanupFixture(t)
	first, second := fixture.pending(), fixture.pending()
	cause := errors.New("original operation")
	resultErr := errors.Join(cause, fmt.Errorf("nested: %w", &InFlightError{Pending: first}), &InFlightError{Pending: second}, &InFlightError{Pending: first})
	finishPrivateBootstrap(&fixture.lock, &resultErr)
	if !errors.As(resultErr, &fixture.owner) || fixture.owner == nil || fixture.lock != nil {
		t.Fatalf("actual lock cleanup owner is unreachable: %v", resultErr)
	}
	if !errors.Is(resultErr, cause) || len(transport.PendingHandles(resultErr)) != 2 {
		t.Fatalf("original pending graph was changed: %v", resultErr)
	}
	if !errors.Is(fixture.owner.Close(), protocol.ErrInFlight) {
		t.Fatal("cleanup Close released or waited for unfinished work")
	}
	if !fixture.owner.CleanupPending() {
		t.Fatal("unfinished native custody was hidden")
	}
	fixture.assertLocked(t)
	transport.CompletePending(first, CommandResult{})
	fixture.assertLocked(t)
	select {
	case <-fixture.owner.Done():
		t.Fatal("cleanup completed before every command")
	default:
	}
	lateErr := errors.New("late command failure")
	transport.CompletePending(second, CommandResult{Err: lateErr})
	awaitBootstrapCleanup(t, fixture.owner)
	if fixture.owner.CleanupPending() || !errors.Is(fixture.owner.Err(), lateErr) || errors.Is(resultErr, lateErr) {
		t.Fatalf("late result crossed the diagnostics/error-policy boundary: %v", fixture.owner.Err())
	}
	fixture.assertReleased(t)
}

func TestBootstrapCleanupPreservesPureInFlightProjection(t *testing.T) {
	fixture := newBootstrapCleanupFixture(t)
	pending := fixture.pending()
	resultErr := error(&InFlightError{Pending: pending})
	finishPrivateBootstrap(&fixture.lock, &resultErr)
	if !errors.As(resultErr, &fixture.owner) {
		t.Fatal("cleanup owner missing")
	}
	isInFlight := func(err error) bool { return errors.Is(err, protocol.ErrInFlight) }
	if !prooferr.AllErrorCauses(resultErr, isInFlight) {
		t.Fatalf("clean owner changed pending classification: %v", resultErr)
	}
	transport.CompletePending(pending, CommandResult{})
	awaitBootstrapCleanup(t, fixture.owner)
	if fixture.owner.Err() != nil || !prooferr.AllErrorCauses(resultErr, isInFlight) {
		t.Fatalf("successful cleanup invented a fault: %v", resultErr)
	}
	fixture.assertReleased(t)
}

func TestBootstrapCleanupLateNestedPendingRetainsNativeLock(t *testing.T) {
	fixture := newBootstrapCleanupFixture(t)
	first, child := fixture.pending(), fixture.pending()
	resultErr := error(&InFlightError{Pending: first})
	finishPrivateBootstrap(&fixture.lock, &resultErr)
	if !errors.As(resultErr, &fixture.owner) {
		t.Fatal("cleanup owner missing")
	}
	transport.CompletePending(first, CommandResult{Err: errors.Join(&InFlightError{Pending: child}, &InFlightError{Pending: first})})
	fixture.assertLocked(t)
	childErr := errors.New("nested completion fault")
	transport.CompletePending(child, CommandResult{Err: childErr})
	awaitBootstrapCleanup(t, fixture.owner)
	if !errors.Is(fixture.owner.Err(), childErr) || errors.Is(resultErr, childErr) {
		t.Fatalf("late nested diagnostics were lost or changed policy: %v", fixture.owner.Err())
	}
	fixture.assertReleased(t)
}

func TestBootstrapCleanupSettledResultRetainsUnfinishedChild(t *testing.T) {
	fixture := newBootstrapCleanupFixture(t)
	first, child := fixture.pending(), fixture.pending()
	transport.CompletePending(first, CommandResult{Err: &InFlightError{Pending: child}})
	resultErr := error(&InFlightError{Pending: first})
	finishPrivateBootstrap(&fixture.lock, &resultErr)
	if !errors.As(resultErr, &fixture.owner) {
		t.Fatal("settled parent lost unfinished child cleanup")
	}
	fixture.assertLocked(t)
	transport.CompletePending(child, CommandResult{})
	awaitBootstrapCleanup(t, fixture.owner)
	fixture.assertReleased(t)
}

func TestBootstrapCleanupReleaseFaultIsOwnedAndReported(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "closed-bootstrap")
	if err != nil {
		t.Fatal(err)
	}
	if err = file.Close(); err != nil {
		t.Fatal(err)
	}
	lock := &bootstrapLock{file: file}
	pending := transport.NewPending(nil, nil)
	reported := make(chan error, 1)
	owner := retainBootstrapLock(&lock, []*Pending{pending}, func(err error) { reported <- err })
	transport.CompletePending(pending, CommandResult{})
	awaitBootstrapCleanup(t, owner)
	if !errors.Is(owner.Err(), os.ErrClosed) || owner.CleanupPending() || !errors.Is(owner, os.ErrClosed) {
		t.Fatalf("failed native close lost its release fault or reused a Go handle: %v", owner.Err())
	}
	if prooferr.AllErrorCauses(owner, func(err error) bool { return errors.Is(err, protocol.ErrInFlight) }) {
		t.Fatal("release fault was softened into command uncertainty")
	}
	if !strings.Contains(owner.Error(), "completed with release fault") || !strings.Contains(owner.Error(), os.ErrClosed.Error()) {
		t.Fatalf("release diagnostic hid the completed close fault: %v", owner)
	}
	select {
	case err := <-reported:
		if !errors.Is(err, os.ErrClosed) {
			t.Fatalf("legacy report lost native close fault: %v", err)
		}
	case <-time.After(hanglimit.Duration):
		t.Fatal("legacy release report was dropped")
	}
	if !errors.Is(owner.Close(), os.ErrClosed) {
		t.Fatal("cleanup status discarded unresolved release fault")
	}
}

func TestBootstrapCleanupRepeatedCloseKeepsHistoryAfterNativeRelease(t *testing.T) {
	fixture := newBootstrapCleanupFixture(t)
	pending := fixture.pending()
	resultErr := error(&InFlightError{Pending: pending})
	finishPrivateBootstrap(&fixture.lock, &resultErr)
	if !errors.As(resultErr, &fixture.owner) {
		t.Fatal("cleanup owner missing")
	}
	commandErr := errors.New("completed command failed")
	transport.CompletePending(pending, CommandResult{Err: commandErr})
	awaitBootstrapCleanup(t, fixture.owner)
	for range 2 {
		if !errors.Is(fixture.owner.Close(), commandErr) || fixture.owner.CleanupPending() {
			t.Fatalf("historical fault confused native custody: %v", fixture.owner.Err())
		}
		if !errors.Is(fixture.owner.Err(), commandErr) || errors.Is(resultErr, commandErr) {
			t.Fatal("cleanup status erased diagnostics or changed the callback policy")
		}
		fixture.assertReleased(t)
	}
}

func TestBootstrapCleanupRetirementBlocksNewControlLeaseDuplicates(t *testing.T) {
	fixture := newBootstrapCleanupFixture(t)
	original := fixture.lock
	accepted, err := original.duplicateForControlOwner()
	if err != nil {
		t.Fatal(err)
	}
	acceptedClosed := false
	t.Cleanup(func() {
		if !acceptedClosed {
			if closeErr := accepted.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}
	})
	pending := fixture.pending()
	resultErr := error(&InFlightError{Pending: pending})
	finishPrivateBootstrap(&fixture.lock, &resultErr)
	if !errors.As(resultErr, &fixture.owner) {
		t.Fatal("cleanup owner missing")
	}
	duplicate, duplicateErr := original.duplicateForControlOwner()
	if duplicate != nil {
		duplicateErr = errors.Join(duplicateErr, duplicate.Close())
	}
	if !errors.Is(duplicateErr, os.ErrClosed) {
		t.Fatalf("stale non-shutdown scope duplicated a retired lock: %v", duplicateErr)
	}
	if _, statErr := accepted.Stat(); statErr != nil {
		t.Fatalf("retirement invalidated an accepted duplicate: %v", statErr)
	}
	transport.CompletePending(pending, CommandResult{})
	awaitBootstrapCleanup(t, fixture.owner)
	fixture.assertLocked(t)
	if err = accepted.Close(); err != nil {
		t.Fatal(err)
	}
	acceptedClosed = true
	fixture.assertReleased(t)
}
