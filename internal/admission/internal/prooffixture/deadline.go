package prooffixture

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/testutil/causeassert"
	"golang.org/x/sys/unix"
)

// lifetimeLaunchReadLock is the exclusive operation-lock acquisition, counted
// from the start of one recorded-facts scan of a completed managed inspection,
// whose transaction verifies the lifetime registration and then inventories
// the launch records. The tests assert the deadline reached that inventory.
const LifetimeLaunchReadLock = 4

// DeadlineFault lets the bounded inspection read deadline pass while
// the at-th exclusive operation lock is being taken, so the transaction's
// earlier record reads succeed and its launch inventory meets the deadline,
// and then fails every directory proof unless allowProof selects the
// deadline-only control.
type DeadlineFault struct {
	faultfixture.BaseFaultInjector
	At         int
	Wait       time.Duration
	locks      int
	Expired    atomic.Bool
	AllowProof bool
}

func (*DeadlineFault) OnLockFileBarrier(string) error      { return nil }
func (*DeadlineFault) OnLockParentDirBarrier(string) error { return nil }

func (f *DeadlineFault) OnFlock(path string, operation int) error {
	if operation&unix.LOCK_EX == 0 || !strings.HasSuffix(path, ".operation.lock") {
		return nil
	}
	f.locks++
	if f.locks == f.At {
		time.Sleep(f.Wait)
		f.Expired.Store(true)
	}
	return nil
}

func (f *DeadlineFault) OnDirBarrier(string) error {
	if f.Expired.Load() && !f.AllowProof {
		return errors.New("injected directory barrier failure")
	}
	return nil
}

func (f *DeadlineFault) OnPostLinkDirBarrier(string) error { return f.OnDirBarrier("") }

// requireDeadlineBesideFailedProof requires the joined failure: the failed
// proof kept, beside the deadline that ended the read, and no facts.
func RequireDeadlineBesideFailedProof(t *testing.T, step string, facts []byte, err error) {
	t.Helper()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("%s did not meet the read deadline: %v", step, err)
	}
	causeassert.Reject(t, step, err, inspectioncontract.ErrAdmissionExpired)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || facts != nil {
		t.Fatalf("%s = %s, %v; want the failed proof kept beside the deadline", step, facts, err)
	}
}

// Delay the read but let the proof succeed. The first unlock of that same
// transaction fails; the operation still owns the lock until Close retries it.
type deadlineUnlockFault struct {
	DeadlineFault
	unlocks atomic.Int32
}

func (f *deadlineUnlockFault) OnFlock(path string, operation int) error {
	if operation == unix.LOCK_UN && strings.HasSuffix(path, ".operation.lock") && f.Expired.Load() && f.unlocks.Add(1) == 1 {
		return unix.EIO
	}
	return f.DeadlineFault.OnFlock(path, operation)
}

func FailDeadlineUnlock(t *testing.T, store *taskdir.Store, operation *inspectionop.Operation, lock int, delay time.Duration) {
	t.Helper()
	fault := &deadlineUnlockFault{DeadlineFault: DeadlineFault{At: lock, Wait: delay, AllowProof: true}}
	store.SetFaultInjector(fault)
	t.Cleanup(func() {
		defer store.SetFaultInjector(nil)
		if err := operation.Close(); err != nil {
			t.Error(err)
		}
		if attempts := fault.unlocks.Load(); attempts != 2 {
			t.Errorf("operation unlock attempts = %d, want one failure and one successful retry", attempts)
		}
	})
}

func RequireDeadlineAndUnlockFault(t *testing.T, facts []byte, err error) {
	t.Helper()
	if facts != nil || !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, unix.EIO) ||
		errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("read = %s, %v; want the deadline and native unlock failure", facts, err)
	}
	causeassert.Reject(t, "deadline and unlock fault", err, inspectioncontract.ErrAdmissionExpired)
}
