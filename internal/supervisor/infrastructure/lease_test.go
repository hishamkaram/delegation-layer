package infrastructure

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/lifetime/testsupport/fixturepath"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/instanceprobe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/leasefixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
	"golang.org/x/sys/unix"
)

func acquire(t *testing.T, path string) *Lease {
	t.Helper()
	lease, ok, err := TryAcquireLease(t.Context(), path)
	if err != nil || !ok {
		t.Fatalf("acquire: %v, %v", ok, err)
	}
	t.Cleanup(func() {
		if err := lease.Close(); err != nil {
			t.Error(err)
		}
	})
	return lease
}

func assertAvailable(t *testing.T, path string, want bool) {
	t.Helper()
	lease, ok, err := TryAcquireLease(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if lease != nil {
		if err := lease.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if ok != want {
		t.Fatalf("available = %v, want %v", ok, want)
	}
}

func TestLeaseInheritedReferenceRetainsExclusion(t *testing.T) {
	path := leasefixture.Path(t)
	parent := acquire(t, path)
	assertAvailable(t, path, false)
	var duplicate *os.File
	err := parent.WithHeldFile(t.Context(), func(file *os.File) error {
		fd, err := unix.Dup(int(file.Fd()))
		if err != nil {
			return err
		}
		duplicate = os.NewFile(uintptr(fd), path)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	child, err := AdoptInheritedLease(duplicate, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := child.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := child.WithHeldFile(t.Context(), func(file *os.File) error {
		flags, err := unix.FcntlInt(file.Fd(), unix.F_GETFD, 0)
		if err != nil {
			return err
		}
		if flags&unix.FD_CLOEXEC == 0 {
			t.Error("adopted descriptor lacks CLOEXEC")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := parent.Close(); err != nil {
		t.Fatal(err)
	}
	assertAvailable(t, path, false)
	if err := child.Close(); err != nil {
		t.Fatal(err)
	}
	assertAvailable(t, path, true)
	if err := child.WithHeldFile(t.Context(), func(*os.File) error { t.Error("closed lease callback ran"); return nil }); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed borrow: %v", err)
	}
	assertAvailable(t, path, true)
}

func TestLeaseRejectsChangedPath(t *testing.T) {
	path := leasefixture.Path(t)
	lease := acquire(t, path)
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := lease.WithHeldFile(t.Context(), func(*os.File) error { t.Error("replaced path accepted"); return nil }); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("replacement: %v", err)
	}
}

func TestAdoptRejectsInvalidDescriptors(t *testing.T) {
	for _, kind := range []string{"wrong-inode", "public-mode", "directory", "read-only"} {
		t.Run(kind, func(t *testing.T) {
			path := leasefixture.Path(t)
			held := acquire(t, path)
			file := invalidLeaseDescriptor(t, path, kind)
			if adopted, err := AdoptInheritedLease(file, path); err == nil {
				if closeErr := adopted.Close(); closeErr != nil {
					t.Error(closeErr)
				}
				t.Fatal("invalid inherited descriptor accepted")
			}
			if _, err := file.Stat(); !errors.Is(err, os.ErrClosed) {
				t.Fatalf("failed adoption did not consume descriptor: %v", err)
			}
			if err := held.Close(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCloseSerializesWithBorrower(t *testing.T) {
	directory, permitRemoval := fixturepath.Retained(t, "lease-borrow-")
	base := directory.Path()
	var lease *Lease
	entered, release, borrowed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	releaseBorrower := sync.OnceFunc(func() { close(release) })
	var borrowedErr, closeErr error
	closed := make(chan struct{})
	borrowerStarted := false
	startClose := sync.OnceFunc(func() {
		go func() {
			defer close(closed)
			closeErr = lease.Close()
		}()
	})
	t.Cleanup(func() {
		releaseBorrower()
		if borrowerStarted && !leaseTestCallJoined(borrowed) {
			t.Errorf("borrower did not join; retaining fixture %s", base)
			return
		}
		if lease != nil {
			startClose()
			if resultErr := leaseTestCallResult(closed, &closeErr); resultErr != nil {
				t.Errorf("lease close failed; retaining fixture %s: %v", base, resultErr)
				return
			}
		}
		permitRemoval()
	})
	path := filepath.Join(base, "instance.lock")
	var acquired bool
	var err error
	lease, acquired, err = TryAcquireLease(t.Context(), path)
	if err != nil || !acquired {
		t.Fatalf("acquire: %v, %v", acquired, err)
	}
	borrowerStarted = true
	go func() {
		defer close(borrowed)
		borrowedErr = lease.WithHeldFile(context.Background(), func(file *os.File) error {
			close(entered)
			<-release
			_, err := file.Stat()
			return err
		})
	}()
	awaitLeaseBorrowerEntry(t, entered, borrowed, &borrowedErr)
	// The borrower holds the actual closure guard, rather than a launch barrier.
	if lease.mu.TryLock() {
		lease.mu.Unlock()
		t.Error("borrower did not hold closure guard")
	}
	startClose()
	assertAvailable(t, path, false)
	releaseBorrower()
	if !leaseTestCallJoined(borrowed) {
		t.Fatal("borrower did not return after release")
	}
	if borrowedErr != nil {
		t.Error(borrowedErr)
	}
	if !leaseTestCallJoined(closed) {
		t.Fatal("lease did not close after borrower release")
	}
	if closeErr != nil {
		t.Error(closeErr)
	}
	assertAvailable(t, path, true)
}

func awaitLeaseBorrowerEntry(t *testing.T, entered, borrowed <-chan struct{}, result *error) {
	t.Helper()
	select {
	case <-entered:
	case <-borrowed:
		t.Fatalf("borrower returned before entry: %v", *result)
	case <-time.After(hanglimit.Duration):
		t.Fatal("borrower did not enter")
	}
}

func leaseTestCallResult(done <-chan struct{}, result *error) error {
	if !leaseTestCallJoined(done) {
		return errors.New("lease call did not join")
	}
	return *result
}

func leaseTestCallJoined(done <-chan struct{}) bool {
	select {
	case <-done:
		return true
	case <-time.After(hanglimit.Duration):
		return false
	}
}

func TestLeaseRequiresExistingPrivateParentAndContext(t *testing.T) {
	path := filepath.Join(filepath.Dir(leasefixture.Path(t)), "missing", "instance.lock")
	if _, _, err := TryAcquireLease(t.Context(), path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing parent: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("created parent: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := TryAcquireLease(ctx, leasefixture.Path(t)); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
}

func TestAdoptionDoesNotAcquireFreeFlock(t *testing.T) {
	path := leasefixture.Path(t)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	// Deliberately violate the trusted-held-inheritance precondition to prove
	// this constructor never turns observation into election.
	lease, err := AdoptInheritedLease(file, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := lease.Close(); err != nil {
			t.Error(err)
		}
	})
	assertAvailable(t, path, true)
}

func TestLeaseDescriptorFreeBorrowHonorsClosure(t *testing.T) {
	lease := acquire(t, leasefixture.Path(t))
	called := false
	if err := lease.WithHeld(t.Context(), func() error {
		called = true
		if lease.mu.TryLock() {
			lease.mu.Unlock()
			t.Error("descriptor-free operation escaped the closure guard")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !called {
		t.Fatal("checked operation was not called")
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	if err := lease.WithHeld(t.Context(), func() error { t.Error("closed lease authorized operation"); return nil }); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed descriptor-free borrow: %v", err)
	}
	if err := lease.WithHeld(t.Context(), nil); !errors.Is(err, os.ErrInvalid) {
		t.Fatalf("missing operation: %v", err)
	}
}

func invalidLeaseDescriptor(t *testing.T, path, kind string) *os.File {
	t.Helper()
	other := path
	flags := os.O_RDWR
	if kind == "wrong-inode" {
		other += ".other"
		if err := os.WriteFile(other, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if kind == "public-mode" {
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if kind == "directory" {
		other = filepath.Dir(path)
		flags = os.O_RDONLY
	}
	if kind == "read-only" {
		flags = os.O_RDONLY
	}
	file, err := os.OpenFile(other, flags, 0)
	if err != nil {
		t.Fatal(err)
	}
	return file
}

func TestOwnerStopLeaseProbeHoldsExactExistingInodeThroughObservation(t *testing.T) {
	path := leasefixture.Path(t)
	lease := acquire(t, path)
	called := false
	err := instanceprobe.Observe(t.Context(), path, func() error { called = true; return nil })
	if err != nil || called {
		t.Fatalf("held lease invoked observation: observed=%t error=%v", called, err)
	}
	if err = lease.Close(); err != nil {
		t.Fatal(err)
	}
	observedErr := errors.New("read-only observation failed")
	err = instanceprobe.Observe(t.Context(), path, func() error {
		called = true
		contender, acquired, cause := TryAcquireLease(t.Context(), path)
		if contender != nil {
			cause = errors.Join(cause, contender.Close())
		}
		if acquired || cause != nil {
			t.Errorf("probe did not retain exclusion: acquired=%t error=%v", acquired, cause)
		}
		return observedErr
	})
	if !called || !errors.Is(err, observedErr) {
		t.Fatalf("probe lost observation failure: observed=%t error=%v", called, err)
	}
	assertAvailable(t, path, true)
}

func TestOwnerStopLeaseProbeRejectsReplacementDuringObservation(t *testing.T) {
	path := leasefixture.Path(t)
	lease := acquire(t, path)
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	err := instanceprobe.Observe(t.Context(), path, func() error {
		if renameErr := os.Rename(path, filepath.Join(filepath.Dir(path), "retained.lock")); renameErr != nil {
			return renameErr
		}
		return os.WriteFile(path, nil, 0o600)
	})
	if !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("changed lease path accepted: %v", err)
	}
}
