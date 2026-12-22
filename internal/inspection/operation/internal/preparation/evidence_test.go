package preparation_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	settlementrecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/maintenance"
	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/prooffault"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestObserveInspectionPreparationKeepsClaimAndRejectsCorruptRequest(t *testing.T) {
	store, request, binding := opfixture.New(t)
	binding.RunnerOwnership = taskmeta.RunnerOwnershipManaged
	binding.WorkerExitProof = contract.WorkerExitProofGuardianWaitV1
	operation, err := opjournal.OpenOperation(store, request, binding, time.Now())
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, operation.Close()) })
	_, err = operation.ClaimSubmissionContext(t.Context(), time.Now())
	opfixture.Must(t, err)
	claimPath := filepath.Join(store.Root, "inspections", request.TaskID, recordname.Submission)
	before, err := os.ReadFile(claimPath)
	opfixture.Must(t, err)
	opfixture.Must(t, opjournal.ObserveMaintenanceContext(t.Context(), store, request.TaskID, settlementrecord.MaintenanceQueue{}, nil, taskdir.ObserveControlReads, func(observation opjournal.MaintenanceObservation) error {
		if !observation.Lifetime.PreparationOnly {
			t.Fatal("request and submission claim were not recognized as preparation")
		}
		return nil
	}))
	after, err := os.ReadFile(claimPath)
	opfixture.Must(t, err)
	if string(before) != string(after) {
		t.Fatal("observation changed submission claim")
	}
	opfixture.Must(t, os.WriteFile(filepath.Join(store.Root, "inspections", request.TaskID, recordname.Request), []byte("{"), 0o600))
	called := false
	err = opjournal.ObserveMaintenanceContext(t.Context(), store, request.TaskID, settlementrecord.MaintenanceQueue{}, nil, taskdir.ObserveControlReads, func(opjournal.MaintenanceObservation) error {
		called = true
		return nil
	})
	if called || err == nil || task.RecordAbsent(err) {
		t.Fatalf("corrupt request observation: called=%v err=%v", called, err)
	}
}

func TestMaintenanceRejectsDamagedClaimEvenWithReceipt(t *testing.T) {
	store, request, binding := opfixture.New(t)
	binding.RunnerOwnership = taskmeta.RunnerOwnershipManaged
	binding.WorkerExitProof = contract.WorkerExitProofGuardianWaitV1
	operation, err := opjournal.OpenOperationContext(t.Context(), store, request, binding, time.Now())
	opfixture.Must(t, err)
	t.Cleanup(func() { opfixture.Must(t, operation.Close()) })
	_, err = operation.ClaimSubmissionContext(t.Context(), time.Now())
	opfixture.Must(t, err)
	opfixture.Must(t, operation.RecordReceiptContext(t.Context(), 7))

	read := func(mode taskdir.ControlReading) (bool, error) {
		called := false
		readErr := opjournal.ObserveMaintenanceContext(t.Context(), store, request.TaskID, settlementrecord.MaintenanceQueue{}, nil, mode, func(observation opjournal.MaintenanceObservation) error {
			called = true
			if observation.Lifetime.PreparationOnly {
				t.Error("receipted inspection was treated as preparation only")
			}
			return nil
		})
		return called, readErr
	}
	if called, readErr := read(taskdir.ProveControlReads); !called || readErr != nil {
		t.Fatalf("valid receipt: called=%v err=%v", called, readErr)
	}

	path := filepath.Join(store.Root, "inspections", request.TaskID, recordname.Submission)
	opfixture.Must(t, os.WriteFile(path, []byte(`{"schema_version":1,"schema_version":2}`), 0o600))
	// The first proof opens the operation. Fail the observation's own proof.
	fault := &prooffault.Counted{Fail: 2}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	if called, readErr := read(taskdir.ObserveControlReads); called || !errors.Is(readErr, controlrecord.ErrDuplicateKey) || fault.Seen() != 0 {
		t.Fatalf("damaged claim report: called=%v err=%v proofs=%d", called, readErr, fault.Seen())
	}
	if called, readErr := read(taskdir.ProveControlReads); called || !errors.Is(readErr, prooferr.ErrUncertainDurability) || errors.Is(readErr, controlrecord.ErrDuplicateKey) {
		t.Fatalf("damaged claim during failed proof: called=%v err=%v", called, readErr)
	}
	if called, readErr := read(taskdir.ProveControlReads); called || !errors.Is(readErr, controlrecord.ErrDuplicateKey) || errors.Is(readErr, prooferr.ErrUncertainDurability) {
		t.Fatalf("damaged claim after proof recovery: called=%v err=%v", called, readErr)
	}
}
