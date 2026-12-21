package closure

import (
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
	operationfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operation"
	"golang.org/x/sys/unix"
)

// refuseDirectoryBarriers fails every directory barrier, so no record can be
// proven durable while it is installed.
type refuseDirectoryBarriers struct {
	faultfixture.BaseFaultInjector
	barriers int
}

func (f *refuseDirectoryBarriers) OnDirBarrier(string) error {
	f.barriers++
	return errors.New("injected directory barrier failure")
}

// Recovery returns the closure proof that release, forget and capture commit
// on. A closed closure whose records cannot be proven durable is uncertain
// durability and yields no proof, never a closure a crash could remove.
func TestWorkspaceRecoveryProofRequiresDurableClosure(t *testing.T) {
	store, operation := operationfixture.NewOperation(t)
	t.Cleanup(func() {
		store.SetFaultInjector(nil)
		if err := operation.Close(); err != nil {
			t.Error(err)
		}
	})
	operationlife.SeedRealOperationClosure(t, store, operation, ReadOperationProof)

	fault := &refuseDirectoryBarriers{}
	store.SetFaultInjector(fault)
	proof, err := workspaceNativeOperationProof(t.Context(), operation)
	store.SetFaultInjector(nil)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || proof.TerminationSHA256() != "" || fault.barriers == 0 {
		t.Fatalf("recovery proof with a failed barrier = %+v, %v after %d barriers; want uncertain durability and no proof", proof, err, fault.barriers)
	}

	// A report handle proves nothing, so it cannot stand in for the acting
	// handle whose proof recovery hands to a committing caller.
	proof, err = workspaceNativeOperationProof(t.Context(), operation.Reporting())
	if !errors.Is(err, taskdir.ErrReportLifetime) || proof.TerminationSHA256() != "" {
		t.Fatalf("recovery proof through a report handle = %+v, %v; want a refusal and no proof", proof, err)
	}

	proof, err = workspaceNativeOperationProof(t.Context(), operation)
	if err != nil || proof.TerminationSHA256() == "" || proof.WorkerWaitSHA256() == "" {
		t.Fatalf("recovery proof = %+v, %v; want the durable closed closure", proof, err)
	}
}

// Every acting workspace reader commits on the closure it proves, so the
// closure must rest on records proven durable: a report handle and a failed
// proof each yield no proof, whether the native lifetime closed or only the
// unlaunched fence closed it.
func TestWorkspaceActorsRequireADurableClosure(t *testing.T) {
	for _, shape := range []struct {
		name      string
		fenceOnly bool
	}{{"native closed", false}, {"fence only", true}} {
		t.Run(shape.name, func(t *testing.T) {
			store, operation := newClosedOperation(t, shape.fenceOnly)

			proof, err := ReadOperationProof(t.Context(), operation)
			if err != nil || !proof.Closed() || (proof.UnlaunchedSHA256() != "") != shape.fenceOnly {
				t.Fatalf("acting proof = %+v, %v; want the closed %s closure", proof, err, shape.name)
			}

			report := operation.Reporting()
			if proof, err = ReadOperationProof(t.Context(), report); !errors.Is(err, taskdir.ErrReportLifetime) || proof.Closed() {
				t.Fatalf("acting proof through a report handle = %+v, %v; want a refusal and no proof", proof, err)
			}
			if proof, err = OperationClosed(t.Context(), report); !errors.Is(err, taskdir.ErrReportLifetime) || proof.Closed() {
				t.Fatalf("operation closure through a report handle = %+v, %v; want a refusal and no proof", proof, err)
			}

			fault := &refuseDirectoryBarriers{}
			store.SetFaultInjector(fault)
			proof, err = ReadOperationProof(t.Context(), operation)
			store.SetFaultInjector(nil)
			if !errors.Is(err, prooferr.ErrUncertainDurability) || proof.Closed() || fault.barriers == 0 {
				t.Fatalf("acting proof with a failed barrier = %+v, %v after %d barriers; want uncertain durability and no proof", proof, err, fault.barriers)
			}
		})
	}
}

// newClosedOperation returns an acting operation closed by a real guardian
// run, or, past its deadline, only by its sealed unlaunched fence.
func newClosedOperation(t *testing.T, fenceOnly bool) (*taskdir.Store, *workspaceoperation.Operation) {
	t.Helper()
	var store *taskdir.Store
	var operation *workspaceoperation.Operation
	if fenceOnly {
		store, operation = operationfixture.NewOperationDeadline(t, time.Now().Add(-time.Minute))
	} else {
		store, operation = operationfixture.NewOperation(t)
	}
	t.Cleanup(func() {
		store.SetFaultInjector(nil)
		if err := operation.Close(); err != nil {
			t.Error(err)
		}
	})
	if !fenceOnly {
		operationlife.SeedRealOperationClosure(t, store, operation, ReadOperationProof)
		return store, operation
	}
	if _, err := operation.SealLifetimeUnlaunchedContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	return store, operation
}

// failFirstOperationUnlock fails only the first unlock of the operation
// journal lock after it is installed.
type failFirstOperationUnlock struct {
	faultfixture.BaseFaultInjector
	cause  error
	failed atomic.Bool
}

func (*failFirstOperationUnlock) OnLockFileBarrier(string) error      { return nil }
func (*failFirstOperationUnlock) OnLockParentDirBarrier(string) error { return nil }
func (f *failFirstOperationUnlock) OnFlock(path string, operation int) error {
	if filepath.Base(path) == ".operation.lock" && operation&unix.LOCK_UN != 0 && f.failed.CompareAndSwap(false, true) {
		return f.cause
	}
	return nil
}

// A pending native closure read by a transaction whose unlock failed is that
// fault, not a pending closure: the sealed fence must not turn it into a
// proof, and the caller sees the unlock fault.
func TestWorkspaceClosureKeepsAFailedUnlockBesidePending(t *testing.T) {
	store, operation := newClosedOperation(t, true)
	unlock := errors.New("injected operation journal unlock failure")
	fault := &failFirstOperationUnlock{cause: unlock}
	store.SetFaultInjector(fault)
	proof, err := ReadOperationProof(t.Context(), operation)
	store.SetFaultInjector(nil)
	if !fault.failed.Load() {
		t.Fatal("the closure read never unlocked the operation journal")
	}
	if !errors.Is(err, unlock) || proof.Closed() {
		t.Fatalf("pending closure beside a failed unlock = %+v, %v; want the unlock fault and no proof", proof, err)
	}
}
