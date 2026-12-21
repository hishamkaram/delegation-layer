package operation

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

func TestInspectionStopRequiresSavedTarget(t *testing.T) {
	_, op := opfixture.Open(t, OpenOperation, "")
	if permit, _, err := op.ClaimStop(op.Deadline()); permit != nil || !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stop without saved target authorized")
	}
	opfixture.Must(t, op.RecordReceipt(42))
	if permit, _, err := op.ClaimStop(op.Deadline()); err != nil || permit == nil {
		t.Fatalf("saved target did not authorize stop: permit=%v err=%v", permit, err)
	}
}

func TestInspectionStopRequiresExactDeadline(t *testing.T) {
	_, op := opfixture.Open(t, OpenOperation, "")
	opfixture.Must(t, op.RecordReceipt(42))
	if permit, _, err := op.ClaimStop(op.Deadline().Add(time.Second)); permit != nil || !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatal("changed deadline authorized")
	}
}

func TestInspectionStopRejectsClosedOperationWithSavedTarget(t *testing.T) {
	_, op := opfixture.Open(t, OpenOperation, "")
	opfixture.Must(t, op.RecordReceipt(42))
	opfixture.Must(t, op.Close())
	permit, request, err := op.ClaimStop(op.Deadline())
	if permit != nil || request.NumericTaskID != 0 || !prooferr.DecisionIs(err, task.ErrEvidenceFault) || !errors.Is(err, os.ErrClosed) {
		t.Fatalf("closed stop = %v, %+v, %v, want only evidence fault with closed cause", permit, request, err)
	}
	reopened, err := LoadOperation(op.store, op.Request().IdentityID())
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, reopened.Close()) })
	permit, request, err = reopened.ClaimStop(reopened.Deadline())
	if permit == nil || request.NumericTaskID != 42 || err != nil {
		t.Fatalf("reopened stop = %v, %+v, %v, want fresh permit", permit, request, err)
	}
}

func TestInspectionStopKeepsLeaseFailures(t *testing.T) {
	for _, cause := range []error{syscall.EACCES, syscall.EIO, os.ErrClosed} {
		t.Run(cause.Error(), func(t *testing.T) {
			_, op := opfixture.Open(t, OpenOperation, "")
			opfixture.Must(t, op.RecordReceipt(42))
			fault := &receiptLockFault{refusalUnlockFault{failure: cause}}
			op.store.SetFaultInjector(fault)
			t.Cleanup(func() { op.store.SetFaultInjector(nil) })
			permit, _, err := op.ClaimStop(op.Deadline())
			if !fault.fired || permit != nil || !errors.Is(err, cause) || errors.Is(err, task.ErrEvidenceFault) {
				t.Fatalf("failed lease = %v, %v, want only %v", permit, err, cause)
			}
		})
	}
	t.Run("unlock after publication", func(t *testing.T) {
		_, op := opfixture.Open(t, OpenOperation, "")
		opfixture.Must(t, op.RecordReceipt(42))
		fault := &refusalUnlockFault{failure: os.ErrClosed}
		op.store.SetFaultInjector(fault)
		t.Cleanup(func() { op.store.SetFaultInjector(nil) })
		permit, _, err := op.ClaimStop(op.Deadline())
		if !fault.fired || permit != nil || !errors.Is(err, os.ErrClosed) || errors.Is(err, task.ErrEvidenceFault) {
			t.Fatalf("failed unlock = %v, %v, want only closed cause", permit, err)
		}
		opfixture.Must(t, op.Close())
		reopened, err := LoadOperation(op.store, op.Request().IdentityID())
		opfixture.Must(t, err)
		t.Cleanup(func() { opfixture.Must(t, reopened.Close()) })
		if retry, _, retryErr := reopened.ClaimStop(reopened.Deadline()); retry != nil || !prooferr.DecisionIs(retryErr, contract.ErrStopAlreadyClaimed) {
			t.Fatalf("retry after failed unlock = %v, %v, want already claimed", retry, retryErr)
		}
	})
}

func TestInspectionStopPermitBindsTargetAndIsOneShot(t *testing.T) {
	_, op := opfixture.Open(t, OpenOperation, "")
	opfixture.Must(t, op.RecordReceipt(42))
	permit, request, err := op.ClaimStop(op.Deadline())
	opfixture.Must(t, err)
	if request.NumericTaskID != 42 || request.Supervisor != op.Request().Binding.Supervisor {
		t.Fatal("stop target binding lost")
	}
	if permit.InspectionStopRootID() != op.Request().RootID || permit.InspectionStopTaskID() != op.Request().TaskID || permit.InspectionStopSupervisor() != op.Request().Binding.Supervisor {
		t.Fatalf("stop permit lost immutable request binding: root=%q task=%q supervisor=%+v", permit.InspectionStopRootID(), permit.InspectionStopTaskID(), permit.InspectionStopSupervisor())
	}
	target := permit.InspectionStopNumericTaskID()
	if target == nil || *target != 42 {
		t.Fatalf("stop permit target missing: %v", target)
	}
	*target = 43
	if fresh := permit.InspectionStopNumericTaskID(); fresh == nil || *fresh != 42 {
		t.Fatalf("stop permit target was not defensively copied: %v", fresh)
	}
	opfixture.Must(t, permit.Consume())
	if !errors.Is(permit.Consume(), task.ErrPermitAlreadyUsed) {
		t.Fatal("stop permit reusable")
	}
	if next, _, claimErr := op.ClaimStop(op.Deadline()); next != nil || !errors.Is(claimErr, contract.ErrStopAlreadyClaimed) {
		t.Fatal("replayed stop granted authority")
	}
}

func TestInspectionStopAcknowledgmentNeverImpliesTermination(t *testing.T) {
	_, op := opfixture.Open(t, OpenOperation, "")
	opfixture.Must(t, op.RecordReceipt(42))
	_, _, err := op.ClaimStop(op.Deadline())
	opfixture.Must(t, err)
	if err = op.RecordStopReply(43, "kill", true); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatal("wrong acknowledgment target accepted")
	}
	if err = op.RecordStopReply(42, "retry", true); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatal("unknown stop action accepted")
	}
	opfixture.Must(t, op.RecordStopReply(42, "kill", true))
	var observation contract.StopObservationRecord
	if err = readControlRecord(op.control, recordname.StopObservation, &observation); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("acknowledgment invented termination")
	}
	if err = op.RecordStopObservation(43); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatal("wrong termination target accepted")
	}
	opfixture.Must(t, op.RecordStopObservation(42))
	opfixture.Must(t, readControlRecord(op.control, recordname.StopObservation, &observation))
	if observation.State != "ended" || observation.NumericTaskID != 42 {
		t.Fatal("independent observation lost")
	}
}

func TestInspectionStopBlocksEligibilityEvenAfterClockMovesBackward(t *testing.T) {
	_, op := opfixture.Open(t, OpenOperation, "")
	_, err := op.ClaimStart(time.Unix(101, 0))
	opfixture.Must(t, err)
	opfixture.Must(t, op.RecordReceipt(42))
	_, _, err = op.ClaimStop(op.Deadline())
	opfixture.Must(t, err)
	if err = op.Complete(contract.ResultEligible, []byte(`{"eligible":true}`), time.Unix(102, 0)); !errors.Is(err, contract.ErrAdmissionExpired) {
		t.Fatal("stop intent lost to earlier wall-clock timestamp")
	}
}

func TestInspectionUncertainStopNeverGrantsAnotherPermit(t *testing.T) {
	store, request, binding := opfixture.New(t)
	op, err := OpenOperation(store, request, binding, time.Unix(100, 0))
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, op.Close()) })
	opfixture.Must(t, op.RecordReceipt(42))
	store.SetFaultInjector(&stopPostLinkFault{})
	permit, _, err := op.ClaimStop(op.Deadline())
	if permit != nil || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatal("uncertain stop granted authority")
	}
	store.SetFaultInjector(nil)
	permit, _, err = op.ClaimStop(op.Deadline())
	if permit != nil || !errors.Is(err, contract.ErrStopAlreadyClaimed) {
		t.Fatal("uncertain stop was retried")
	}
}

type stopPostLinkFault struct{ faultfixture.BaseFaultInjector }

func (*stopPostLinkFault) OnPostLinkDirBarrier(path string) error {
	if filepath.Base(path) == recordname.StopRequest {
		return errors.New("injected stop journal barrier failure")
	}
	return nil
}
