package managedproof_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/managedproof"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/lifetimefixture"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/controlpath"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

func TestManagedWorkerProofRequiresWaitDependencies(t *testing.T) {
	for _, name := range []string{controlpath.TerminationName, recordname.Result, recordname.Completion, recordname.Start} {
		t.Run(name, func(t *testing.T) {
			store, op := completedManagedProofOperation(t)
			opfixture.Must(t, os.Remove(filepath.Join(store.Root, "inspections", op.Request().TaskID, name)))
			wait, err := op.ReadLifetimeWorkerWaitContext(t.Context())
			opfixture.Must(t, err)
			if !lifetimerecord.LifetimeWorkerWaitIsQualified(wait) || wait.Result != lifetimerecord.LifetimeWorkerWaitSuccess {
				t.Fatalf("lost qualified successful Wait: %+v", wait)
			}
			result, succeeded, err := op.ReadWorkerResultContext(t.Context())
			if result != nil || succeeded || !errors.Is(err, os.ErrNotExist) || !errors.Is(err, taskfault.ErrIdentityMismatch) || task.RecordAbsent(err) {
				t.Fatalf("missing %s after successful Wait: result=%+v succeeded=%t error=%v", name, result, succeeded, err)
			}
		})
	}
}

func TestManagedWorkerProofRequiresWorkerAfterWaitRead(t *testing.T) {
	store, op := completedManagedProofOperation(t)
	wait, err := op.ReadLifetimeWorkerWaitContext(t.Context())
	opfixture.Must(t, err)
	termination, err := op.ReadLifetimeTerminationContext(t.Context())
	opfixture.Must(t, err)
	// Remove the worker between the canonical Wait read and the production
	// proof reader's secondary read, without relying on scheduler timing.
	opfixture.Must(t, os.Remove(filepath.Join(store.Root, "inspections", op.Request().TaskID, controlpath.WorkerName)))
	result, succeeded, err := managedproof.StartedForTest(t.Context(), op, wait, termination.Cause)
	if result != nil || succeeded || !errors.Is(err, os.ErrNotExist) || !errors.Is(err, taskfault.ErrIdentityMismatch) || task.RecordAbsent(err) {
		t.Fatalf("missing bound worker after Wait read: result=%+v succeeded=%t error=%v", result, succeeded, err)
	}
}

func TestManagedWorkerProofMissingInitialWaitRemainsAbsent(t *testing.T) {
	store, op := completedManagedProofOperation(t)
	opfixture.Must(t, os.Remove(filepath.Join(store.Root, "inspections", op.Request().TaskID, controlpath.WorkerWaitName)))
	result, succeeded, err := op.ReadWorkerResultContext(t.Context())
	if result != nil || succeeded || !task.RecordAbsent(err) {
		t.Fatalf("missing initial Wait is not pending: result=%+v succeeded=%t error=%v", result, succeeded, err)
	}
}

func TestManagedWorkerProofPreservesCanceledDependencyContext(t *testing.T) {
	_, op := completedManagedProofOperation(t)
	wait, err := op.ReadLifetimeWorkerWaitContext(t.Context())
	opfixture.Must(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result, succeeded, err := managedproof.StartedForTest(ctx, op, wait, lifetimerecord.LifetimeTerminationCompleted)
	if result != nil || succeeded || !errors.Is(err, context.Canceled) || errors.Is(err, taskfault.ErrIdentityMismatch) || errors.Is(err, task.ErrEvidenceFault) || task.RecordAbsent(err) {
		t.Fatalf("canceled dependency classified as evidence fault: result=%+v succeeded=%t error=%v", result, succeeded, err)
	}
}

func completedManagedProofOperation(t *testing.T) (*taskdir.Store, *opjournal.Operation) {
	t.Helper()
	store, request, binding := opfixture.New(t)
	binding.RunnerOwnership = taskmeta.RunnerOwnershipManaged
	binding.WorkerExitProof = contract.WorkerExitProofGuardianWaitV1
	now := time.Now().UTC()
	op, err := opjournal.OpenOperation(store, request, binding, now)
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })
	owner, err := ownerlease.Acquire(t.Context(), t, op.AcquireLifetimeOwner)
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, owner.Release()) })
	registration := lifetimefixture.Facts(op.Deadline())
	lifetimefixture.Register(t, op, registration)
	worker, err := op.RecordLifetimeWorker(lifetimefacts.LifetimeWorkerFacts{
		PID: 1001, ProcessStart: "inspection-proof-start", BootID: registration.BootID,
	})
	opfixture.Must(t, err)
	opfixture.Must(t, op.RecordReceipt(42))
	permit, err := op.ClaimStart(now)
	opfixture.Must(t, err)
	opfixture.Must(t, permit.Consume())
	opfixture.Must(t, op.Complete(contract.ResultEligible, []byte(`{"eligible":true}`), now))
	_, err = op.RecordLifetimeTermination(lifetimerecord.LifetimeTerminationCompleted)
	opfixture.Must(t, err)
	_, err = op.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: lifetimefixture.WorkerDigest(t, worker),
		ChildPID:     worker.PID,
		Result:       lifetimerecord.LifetimeWorkerWaitSuccess,
		ExitCode:     lifetimefixture.ExitCode(0),
		ObservedAt:   time.Now().UTC(),
	})
	opfixture.Must(t, err)
	result, succeeded, err := op.ReadWorkerResultContext(t.Context())
	opfixture.Must(t, err)
	if result == nil || !succeeded || result.Reason != contract.ResultEligible {
		t.Fatalf("invalid managed proof fixture: result=%+v succeeded=%t", result, succeeded)
	}
	return store, op
}

// A started worker whose identity was never recorded has its exact Wait
// published before the guardian proves the scope empty (#249). Until that
// termination is durable the inspection is pending, not corrupt evidence; once
// it is durable the worker's exit is a failure, never an eligible result.
func TestManagedUnboundWorkerWaitAwaitsTermination(t *testing.T) {
	store, request, binding := opfixture.New(t)
	binding.RunnerOwnership = taskmeta.RunnerOwnershipManaged
	binding.WorkerExitProof = contract.WorkerExitProofGuardianWaitV1
	op, err := opjournal.OpenOperation(store, request, binding, time.Now().UTC())
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })
	owner, err := ownerlease.Acquire(t.Context(), t, op.AcquireLifetimeOwner)
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, owner.Release()) })
	lifetimefixture.Register(t, op, lifetimefixture.Facts(op.Deadline()))
	opfixture.Must(t, op.RecordReceipt(42))
	_, err = op.RecordLifetimeWorkerWait(lifetimefacts.LifetimeWorkerWaitFacts{
		ChildPID: 1001, Result: lifetimerecord.LifetimeWorkerWaitExitError,
		ExitCode: lifetimefixture.ExitCode(1), ObservedAt: time.Now().UTC(),
	})
	opfixture.Must(t, err)

	result, succeeded, err := op.ReadWorkerResultContext(t.Context())
	if result != nil || succeeded || !task.RecordAbsent(err) {
		t.Fatalf("unbound Wait before termination: result=%+v succeeded=%t error=%v, want pending", result, succeeded, err)
	}

	_, err = op.RecordLifetimeTermination(lifetimerecord.LifetimeTerminationRecovery)
	opfixture.Must(t, err)
	result, succeeded, err = op.ReadWorkerResultContext(t.Context())
	opfixture.Must(t, err)
	if succeeded || (result != nil && result.Reason == contract.ResultEligible) {
		t.Fatalf("unbound Wait after termination: result=%+v succeeded=%t, want worker failure", result, succeeded)
	}
}
