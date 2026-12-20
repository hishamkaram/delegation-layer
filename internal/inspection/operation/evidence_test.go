package operation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"

	"golang.org/x/sys/unix"

	"github.com/hishamkaram/delegation-layer/internal/inspection/internal/testutil/journaltest"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

var errInjectedCompletionStage = errors.New("injected completion stage failure")

type completionStageFault struct {
	faultfixture.BaseFaultInjector
	failed bool
}

func (f *completionStageFault) OnBeforeStageCreate(_, destination string) error {
	if filepath.Base(destination) == recordname.Completion && !f.failed {
		f.failed = true
		return errInjectedCompletionStage
	}
	return nil
}

func TestInspectionCompletionContextRepairsTransientCompletionFailure(t *testing.T) {
	store, request, binding := opfixture.New(t)
	op, err := OpenOperation(store, request, binding, time.Unix(100, 0))
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })
	permit, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, permit.Consume())

	fault := &completionStageFault{}
	store.SetFaultInjector(fault)
	facts := json.RawMessage(`{"eligible":true}`)
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(time.Minute))
	defer cancel()
	if err = op.CompleteContext(ctx, contract.ResultEligible, facts, time.Unix(102, 0)); err != nil {
		t.Fatalf("completion recovery failed: %v", err)
	}
	if !fault.failed {
		t.Fatal("completion stage fault did not run")
	}
	completedResult, completed, err := op.ReadCompletedContext(ctx)
	opfixture.Must(t, err)
	if completedResult.Reason != contract.ResultEligible || completed.RequestSHA256 != op.Digest() {
		t.Fatalf("repaired completion lost identity: result=%+v completion=%+v", completedResult, completed)
	}
}

func TestCanceledCompletionContextPublishesNoResult(t *testing.T) {
	_, op := opfixture.Open(t, OpenOperation, "")
	permit, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, permit.Consume())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err = op.CompleteContext(ctx, contract.ResultEligible, json.RawMessage(`{"eligible":true}`), time.Unix(102, 0)); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled completion returned %v", err)
	}
	var result contract.ResultRecord
	if err = readControlRecord(op.control, recordname.Result, &result); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("canceled completion published result: record=%+v err=%v", result, err)
	}
}

func TestInspectionResultWithoutCompletionIsIneligible(t *testing.T) {
	_, op := opfixture.Open(t, OpenOperation, "")
	_, err := op.control.Put(recordname.Result, contract.ResultRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: op.Digest(), Reason: contract.ResultEligible, Facts: map[string]json.RawMessage{"eligible": json.RawMessage(`true`)}})
	opfixture.Must(t, err)
	if _, _, err = op.ReadCompleted(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("payload alone qualified: %v", err)
	}
}

func TestInspectionReceiptDoesNotDefaultMissingTargetToZero(t *testing.T) {
	for _, target := range []map[string]any{{}, {"numeric_task_id": nil}, {"numeric_task_id": -1}} {
		_, op := opfixture.Open(t, OpenOperation, "")
		target["schema_version"] = task.SchemaVersion
		target["request_sha256"] = op.Digest()
		_, err := op.control.Put(recordname.Receipt, target)
		opfixture.Must(t, err)
		if _, err = op.Receipt(); !errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("missing target was accepted: %v", err)
		}
	}
	_, op := opfixture.Open(t, OpenOperation, "")
	opfixture.Must(t, op.RecordReceipt(0))
	receipt, err := op.Receipt()
	opfixture.Must(t, err)
	if receipt.NumericTaskID == nil || *receipt.NumericTaskID != 0 {
		t.Fatal("valid zero target lost")
	}
	if err = op.RecordReceipt(1); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatal("receipt target changed")
	}
}

// A journal read grants no authority on failure. Its operator can still
// distinguish a bad record from failure to reach the record or release it.
func readAdmissionRecord(t *testing.T, op *Operation, name string) error {
	t.Helper()
	if name == recordname.WorkerUpgrade {
		authorized, err := op.ManagedWorkerUpgradeAuthorizedContext(t.Context())
		if authorized != (err == nil) {
			t.Fatalf("upgrade authorization = %v, %v; expected an existing marker", authorized, err)
		}
		return err
	}
	receipt, err := op.ReceiptContext(t.Context())
	if err != nil && receipt.NumericTaskID != nil {
		t.Fatalf("returned a receipt alongside %v", err)
	}
	if err == nil && (receipt.NumericTaskID == nil || *receipt.NumericTaskID != 42) {
		t.Fatalf("wrong receipt target: %+v", receipt)
	}
	return err
}

func TestAdmissionRecordReadRetainsUnlockFailure(t *testing.T) {
	for _, name := range []string{recordname.Receipt, recordname.WorkerUpgrade} {
		t.Run(name, func(t *testing.T) {
			_, op := opfixture.Open(t, OpenOperation, taskmeta.RunnerOwnershipManaged)
			opfixture.Must(t, op.RecordReceipt(42))
			opfixture.Must(t, op.AuthorizeManagedWorkerUpgradeContext(t.Context()))
			fault := &refusalUnlockFault{failure: unix.EIO}
			op.store.SetFaultInjector(fault)
			t.Cleanup(func() { op.store.SetFaultInjector(nil) })
			err := readAdmissionRecord(t, op, name)
			if !fault.fired || !errors.Is(err, unix.EIO) || errors.Is(err, task.ErrEvidenceFault) {
				t.Errorf("read with failed unlock = %v; want the native fault", err)
			}
			opfixture.Must(t, op.Close())
			replay, err := LoadOperation(op.store, op.Request().IdentityID())
			opfixture.Must(t, err)
			t.Cleanup(func() { opfixture.Must(t, replay.Close()) })
			opfixture.Must(t, readAdmissionRecord(t, replay, name))
		})
	}
}

func TestAdmissionRecordReadProvesMalformedBytes(t *testing.T) {
	for _, name := range []string{recordname.Receipt, recordname.WorkerUpgrade} {
		t.Run(name, func(t *testing.T) {
			_, op := opfixture.Open(t, OpenOperation, taskmeta.RunnerOwnershipManaged)
			dir := operationDir(op.store, op)
			opfixture.Must(t, os.WriteFile(filepath.Join(dir, name), []byte("{"), 0o600))
			journaltest.RequireVerdictOnlyOnceProven(t, op.store, dir, 1, task.ErrEvidenceFault, func() error {
				return readAdmissionRecord(t, op, name)
			})
			fault := &refusalUnlockFault{failure: unix.EIO}
			op.store.SetFaultInjector(fault)
			t.Cleanup(func() { op.store.SetFaultInjector(nil) })
			err := readAdmissionRecord(t, op, name)
			if !fault.fired || !errors.Is(err, task.ErrEvidenceFault) || !errors.Is(err, unix.EIO) {
				t.Fatalf("malformed record and failed unlock = %v; want both failures", err)
			}
		})
	}
}

func TestAdmissionRecordReadPreservesPermissionFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the superuser can read a mode-000 file")
	}
	for _, name := range []string{recordname.Receipt, recordname.WorkerUpgrade} {
		t.Run(name, func(t *testing.T) {
			_, op := opfixture.Open(t, OpenOperation, taskmeta.RunnerOwnershipManaged)
			opfixture.Must(t, op.RecordReceipt(42))
			opfixture.Must(t, op.AuthorizeManagedWorkerUpgradeContext(t.Context()))
			path := filepath.Join(operationDir(op.store, op), name)
			opfixture.Must(t, os.Chmod(path, 0o000))
			t.Cleanup(func() { opfixture.Must(t, os.Chmod(path, 0o600)) })
			err := readAdmissionRecord(t, op, name)
			if !errors.Is(err, os.ErrPermission) || errors.Is(err, task.ErrEvidenceFault) {
				t.Errorf("unreadable record = %v; want permission denied", err)
			}
			opfixture.Must(t, os.Chmod(path, 0o600))
			opfixture.Must(t, readAdmissionRecord(t, op, name))
		})
	}
}

type receiptLockFault struct{ refusalUnlockFault }

func (f *receiptLockFault) OnFlock(path string, operation int) error {
	if operation&unix.LOCK_EX != 0 && filepath.Base(path) == ".operation.lock" && !f.fired {
		f.fired = true
		return f.failure
	}
	return nil
}

func TestReceiptConsumersKeepLeaseFailures(t *testing.T) {
	for _, cause := range []error{task.ErrLockBusy, unix.EIO} {
		t.Run(cause.Error(), func(t *testing.T) {
			_, op := opfixture.Open(t, OpenOperation, "")
			opfixture.Must(t, op.RecordReceipt(42))
			t.Cleanup(func() { op.store.SetFaultInjector(nil) })
			for _, call := range []func() error{
				func() error { return readAdmissionRecord(t, op, recordname.Receipt) },
				func() error { return op.RecordWorkerExitContext(t.Context(), 42, false) },
			} {
				fault := &receiptLockFault{refusalUnlockFault{failure: cause}}
				op.store.SetFaultInjector(fault)
				err := call()
				if !fault.fired || !errors.Is(err, cause) || errors.Is(err, task.ErrEvidenceFault) {
					t.Errorf("lease failure = %v; want %v", err, cause)
				}
			}
			var record contract.WorkerObservationRecord
			if err := readControlRecord(op.control, recordname.WorkerObservation, &record); !task.RecordAbsent(err) {
				t.Fatalf("writer crossed the failed lease: %v", err)
			}
			opfixture.Must(t, op.RecordWorkerExitContext(t.Context(), 42, false))
		})
	}
}

func TestManagedWorkerUpgradeAuthorizationIsCreateOnceAndBoundToRequest(t *testing.T) {
	_, op := opfixture.Open(t, OpenOperation, taskmeta.RunnerOwnershipManaged)
	if authorized, err := op.ManagedWorkerUpgradeAuthorizedContext(context.Background()); err != nil || authorized {
		t.Fatalf("initial managed-worker authorization = %v, err=%v", authorized, err)
	}
	if err := op.AuthorizeManagedWorkerUpgradeContext(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := op.AuthorizeManagedWorkerUpgradeContext(context.Background()); err != nil {
		t.Fatalf("identical managed-worker authorization replay failed: %v", err)
	}
	if authorized, err := op.ManagedWorkerUpgradeAuthorizedContext(context.Background()); err != nil || !authorized {
		t.Fatalf("saved managed-worker authorization = %v, err=%v", authorized, err)
	}
	conflicting := contract.ManagedWorkerUpgradeRecord{SchemaVersion: task.SchemaVersion, RequestSHA256: "different-request"}
	if _, err := op.control.Put(recordname.WorkerUpgrade, conflicting); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("conflicting managed-worker authorization replaced winner: %v", err)
	}

	_, other := opfixture.Open(t, OpenOperation, taskmeta.RunnerOwnershipManaged)
	if _, err := other.control.Put(recordname.WorkerUpgrade, conflicting); err != nil {
		t.Fatal(err)
	}
	if authorized, err := other.ManagedWorkerUpgradeAuthorizedContext(context.Background()); authorized || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("authorization for a different request accepted: %v, err=%v", authorized, err)
	}
}

func TestManagedWorkerUpgradeAuthorizationRequiresManagedOwnership(t *testing.T) {
	for _, ownership := range []string{"", taskmeta.RunnerOwnershipCustom} {
		t.Run(map[string]string{"": "unknown", taskmeta.RunnerOwnershipCustom: "custom"}[ownership], func(t *testing.T) {
			_, op := opfixture.Open(t, OpenOperation, ownership)
			if err := op.AuthorizeManagedWorkerUpgradeContext(context.Background()); !errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("upgrade authorization accepted runner ownership %q: %v", ownership, err)
			}
			_, err := op.control.Put(recordname.WorkerUpgrade, contract.ManagedWorkerUpgradeRecord{
				SchemaVersion: task.SchemaVersion,
				RequestSHA256: op.Digest(),
			})
			opfixture.Must(t, err)
			if authorized, readErr := op.ManagedWorkerUpgradeAuthorizedContext(context.Background()); authorized || !errors.Is(readErr, task.ErrEvidenceFault) {
				t.Fatalf("forged upgrade marker accepted runner ownership %q: authorized=%v err=%v", ownership, authorized, readErr)
			}
		})
	}
}
