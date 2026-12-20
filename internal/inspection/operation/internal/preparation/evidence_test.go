package preparation_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	settlementrecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/maintenance"
	opjournal "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/internal/recordname"
	"github.com/hishamkaram/delegation-layer/internal/inspection/operation/testsupport/opfixture"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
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
