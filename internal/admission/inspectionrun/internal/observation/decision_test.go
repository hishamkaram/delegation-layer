package observation

import (
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	admissionstagefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
)

type transientInspectionOperationLock struct {
	faultfixture.BaseFaultInjector
	failed bool
}

func (*transientInspectionOperationLock) OnLockFileBarrier(string) error {
	return nil
}

func (*transientInspectionOperationLock) OnLockParentDirBarrier(string) error {
	return nil
}

func (f *transientInspectionOperationLock) OnFlock(path string, _ int) error {
	if filepath.Base(path) == ".operation.lock" && !f.failed {
		f.failed = true
		return task.ErrLockBusy
	}
	return nil
}

func TestInspectionStatusCannotOverrideManagedGuardianProof(t *testing.T) {
	for _, tc := range []struct {
		name        string
		writeStatus func(*testing.T, string, *inspectionop.Operation)
	}{
		{
			name: "guardian row failed",
			writeStatus: func(t *testing.T, path string, operation *inspectionop.Operation) {
				writeInspectionPollTestTerminalStatus(t, path, operation, false)
			},
		},
		{
			name:        "guardian row removed",
			writeStatus: writeInspectionPollTestNoMatchStatus,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := supervisorfixtureinspection.NewInspectionStore(t)
			bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
			operation := admissionpollfixture.NewInspectionPollTestOperationAtWithOwnership(t, store, bound, time.Now().UTC(), taskmeta.RunnerOwnershipManaged)
			admissionpollfixture.Complete(t, operation)
			if err := operation.RecordReceiptContext(t.Context(), 7); err != nil {
				t.Fatal(err)
			}
			admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
			statusPath := filepath.Join(filepath.Dir(logPath), "status.json")
			tc.writeStatus(t, statusPath, operation)
			published := make(chan error, 1)
			var publishOnce sync.Once
			client := admissionpollfixture.NewClient(t, bound, logPath, func(event queueprotocol.CommandEvent) {
				if event.Stage == "completed" && slices.Contains(event.Argv, "status") {
					publishOnce.Do(func() {
						published <- operation.RecordWorkerSuccessContext(t.Context(), 7)
					})
				}
			})
			identity := operation.Request().SupervisorIdentity()
			facts, ended, err := pollInspectionStatus(t.Context(), operation, client, &identity, admissionstagefixture.DiscardStageCleanup)
			if publishErr := <-published; publishErr != nil {
				t.Fatal(publishErr)
			}
			if err != nil || !ended || string(facts) != "{\"eligible\":true}\n" {
				t.Fatalf("supervisor row overrode guardian proof: facts=%s ended=%t err=%v", facts, ended, err)
			}
			admissionpollfixture.RequireCommandCount(t, logPath, 1)
		})
	}
}

func TestInspectionGraceUsesDurableProofAfterQueueRemoval(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	operation := admissionpollfixture.NewInspectionPollTestOperationAtWithOwnership(t, store, bound, time.Now().UTC(), taskmeta.RunnerOwnershipManaged)
	admissionpollfixture.Complete(t, operation)
	if err := operation.RecordReceiptContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	if err := operation.RecordWorkerSuccessContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	writeInspectionPollTestNoMatchStatus(t, filepath.Join(filepath.Dir(logPath), "status.json"), operation)
	client := admissionpollfixture.NewClient(t, bound, logPath, nil)

	facts, err := AfterDeadline(t.Context(), operation, client, inspectioncontract.ErrAdmissionExpired)
	if err != nil || string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("grace observation ignored durable proof: facts=%s err=%v", facts, err)
	}
	admissionpollfixture.RequireCommandCount(t, logPath, 0)
}

func TestInspectionAwaitObserverFailureCannotOverrideDurableProof(t *testing.T) {
	_, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperationWithOwnership(
		t, inspectioncontract.ResultEligible, true, false, taskmeta.RunnerOwnershipManaged,
	)
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	if err := operation.RecordWorkerSuccessContext(t.Context(), job.ID); err != nil {
		t.Fatal(err)
	}
	client, err := pueue.NewClient(operation.Request().Binding.Supervisor, pueue.Options{
		Environment: os.Environ(), ObservationTimeout: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := client.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()

	facts, err := Await(
		t.Context(), operation, client, inspectionqueue.Submission{}, admissionstagefixture.DiscardStageCleanup,
	)
	if err != nil || string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("observer setup overrode durable proof: facts=%s err=%v", facts, err)
	}
}

func TestInspectionAwaitRetriesJournalContentionWithinAdmissionDeadline(t *testing.T) {
	store, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperationWithOwnership(
		t, inspectioncontract.ResultEligible, true, false, taskmeta.RunnerOwnershipManaged,
	)
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	if err := operation.RecordWorkerSuccessContext(t.Context(), job.ID); err != nil {
		t.Fatal(err)
	}
	fault := &transientInspectionOperationLock{}
	store.SetFaultInjector(fault)
	defer store.SetFaultInjector(nil)

	facts, err := Await(t.Context(), operation, nil, inspectionqueue.Submission{}, admissionstagefixture.DiscardStageCleanup)
	if err != nil || string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("transient journal contention ended admission: facts=%s err=%v", facts, err)
	}
	if !fault.failed {
		t.Fatal("test did not inject journal lock contention")
	}
}
