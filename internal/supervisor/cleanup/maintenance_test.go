package cleanup

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	supervisorgeneration "github.com/hishamkaram/delegation-layer/internal/supervisor/generation"
	maintenancepolicy "github.com/hishamkaram/delegation-layer/internal/supervisor/maintenance"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scanread"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	lifecyclefixturebudgetfixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/budgetfixture"
	lifecyclefixturelifetimefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/lifetimefixture"
)

// lifetimeBarrierRecorder records every directory barrier and fails the
// barrier of one lifetime record directory.
type lifetimeBarrierRecorder struct {
	faultfixture.BaseFaultInjector

	target   string
	barriers []string
}

func (f *lifetimeBarrierRecorder) OnDirBarrier(path string) error {
	f.barriers = append(f.barriers, path)
	if path == f.target {
		return errors.New("injected lifetime directory barrier failure")
	}
	return nil
}

// The maintenance report reads a closed unpublished task without syncing its
// records, so status never pays for, or fails on, a barrier. The mutating
// owner's scan of the same queue proves the closure it would act on.
func TestMaintenanceQueueReportDoesNotSyncClosedUnpublishedTask(t *testing.T) {
	store, td, _ := lifecyclefixture.NewAppTestTask(t, false)
	t.Cleanup(func() { lifecyclefixture.CloseAppTestTask(t, store, td) })
	meta := lifecyclefixturebudgetfixture.PrepareAppBudgetRecords(t, td)
	lifecyclefixturelifetimefixture.RecordRecoverableLifetime(t, td, "maintenance-report-boot")
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := td.ReadLifetimeWorkerContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	workerData, err := controlrecord.MarshalCanonical(worker)
	if err != nil {
		t.Fatal(err)
	}
	exitCode := 1
	_, waitErr := td.RecordLifetimeWorkerWaitContext(t.Context(), lifetimefacts.LifetimeWorkerWaitFacts{
		WorkerSHA256: taskdigest.ComputeSHA256(workerData), ChildPID: worker.PID,
		Result: lifetimerecord.LifetimeWorkerWaitExitError, ExitCode: &exitCode,
	})
	_, terminationErr := td.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationBudget)
	if err = errors.Join(waitErr, terminationErr, owner.Release()); err != nil {
		t.Fatal(err)
	}
	label := "delegate:" + store.RootID + ":" + td.TaskID
	jobs := []queuestatus.Job{{ID: 7, Label: &label, State: queueprotocol.StateEnded, Group: "default"}}
	group := supervisorgeneration.InspectionGroup(store.RootID, meta.SupervisorConfig)
	scan := func(recording scanread.Mode) ([]string, maintenancepolicy.MaintenanceAssessment, error) {
		fault := &lifetimeBarrierRecorder{target: filepath.Join(td.Dir, "lifetime")}
		store.SetFaultInjector(fault)
		defer store.SetFaultInjector(nil)
		assessment, scanErr := NewCleanup(nil, nil).inspectMigrationQueue(t.Context(), store, group, jobs, recording)
		return fault.barriers, assessment, scanErr
	}

	barriers, assessment, err := scan(scanread.Observe)
	if err != nil || assessment.Readiness != "clear" || len(barriers) != 0 {
		t.Fatalf("maintenance report = %+v, %v with barriers %v; want a clear report and no barrier", assessment, err, barriers)
	}
	// A failed proof is retried; it is no reason to migrate the supervisor.
	if _, _, err = scan(scanread.Record); !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, grouprecord.ErrGroupMigrationRequired) {
		t.Fatalf("owner scan over an unproven closure = %v, want uncertain durability and no migration requirement", err)
	}
}
