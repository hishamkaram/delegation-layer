package host

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/testsupport/statefixture"

	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	"github.com/hishamkaram/delegation-layer/internal/task"

	"golang.org/x/sys/unix"
)

func TestHostLeaseExcludesServeAndRunWithoutOwningE(t *testing.T) {
	store := statefixture.StateStore(t)
	lease, err := AcquireHostLease(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := lease.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	if other, busyErr := AcquireHostLease(t.Context(), store); !errors.Is(busyErr, task.ErrLockBusy) {
		if other != nil {
			if closeErr := other.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		}
		t.Fatalf("second H owner accepted: %v", busyErr)
	}
	flags, err := unix.FcntlInt(uintptr(lease.lock.Fd()), unix.F_GETFD, 0)
	if err != nil || flags&unix.FD_CLOEXEC == 0 {
		t.Fatalf("H can leak into a child: flags=%d err=%v", flags, err)
	}
	execution, err := scheduler.AcquireOwnerLease(t.Context(), store)
	if err != nil {
		t.Fatalf("H also acquired E: %v", err)
	}
	if err = execution.Close(); err != nil {
		t.Fatal(err)
	}
	if err = lease.Close(); err != nil {
		t.Fatal(err)
	}
	other, err := AcquireHostLease(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	if err = other.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestHostLeaseKeepsRootsIndependent(t *testing.T) {
	for range 2 {
		lease, err := AcquireHostLease(t.Context(), statefixture.StateStore(t))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if closeErr := lease.Close(); closeErr != nil {
				t.Error(closeErr)
			}
		})
	}
}
