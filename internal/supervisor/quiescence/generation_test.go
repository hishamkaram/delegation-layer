package quiescence

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	grouprecord "github.com/hishamkaram/delegation-layer/internal/inspection/contract/group"
	inspectionmaintenance "github.com/hishamkaram/delegation-layer/internal/inspection/contract/maintenance"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/internal/generationfixture"
	supervisorroutefixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/routefixture"
	supervisorrowfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/internal/rowfixture"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence/inspectionqueue"
	quiescencelease "github.com/hishamkaram/delegation-layer/internal/supervisor/quiescence/lease"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scanread"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
)

// An inspection queue row saved on a predecessor generation is matched
// through the private supervisor records. The maintenance report reads them
// without a barrier; settlement and a transition scan act on the match and
// fail closed, with no queue, while it cannot be proven.
func TestInspectionQueueGenerationIsProvenOnlyForAnActingCaller(t *testing.T) {
	fixture, _ := supervisorroutefixture.NewWarmContinuationFixture(t)
	store := fixture.Store
	group := grouprecord.GroupRequestRecord{RootID: store.RootID, Supervisor: fixture.Target, Name: (queueprotocol.InspectionIdentity{RootID: store.RootID}).Group(), ParallelTasks: 1}
	rows := supervisorrowfixture.CustodyCleanupFixture{Store: store, Supervisor: fixture.Legacy, Legacy: group}
	taskID := strings.Repeat("a", 32)
	job := rows.UnpreparedInspection(t, "a", 7, inspectioncontract.Binding{})
	jobs := []queuestatus.Job{job}
	recordInspectionGhost(t, store, taskID)
	scan := func(recording scanread.Mode) (scanErr error) {
		if err := quiescencelease.WithMaintenanceLease(t.Context(), store, func(locked context.Context) error {
			scanErr = InspectRuntimeInspection(locked, store, taskID, false, fixture.Target, jobs, recording)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return scanErr
	}
	settle := func() (queue inspectionmaintenance.MaintenanceQueue, settleErr error) {
		if err := quiescencelease.WithMaintenanceLease(t.Context(), store, func(locked context.Context) error {
			queue, settleErr = inspectionqueue.ObserveInspectionMaintenanceQueue(locked, store, fixture.Legacy, fixture.Target, *job.Label, jobs)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return queue, settleErr
	}
	proven := scan(scanread.Record)
	if errors.Is(proven, prooferr.ErrUncertainDurability) {
		t.Fatalf("transition scan with a provable generation = %v", proven)
	}

	restore := generationfixture.FailPrivateSupervisorBarrier(t, filepath.Dir(fixture.Target.ConfigPath))
	if err := scan(scanread.Observe); errors.Is(err, prooferr.ErrUncertainDurability) || (err == nil) != (proven == nil) {
		t.Fatalf("report over an unprovable generation = %v; a report issues no private barrier (proven scan: %v)", err, proven)
	}
	if err := scan(scanread.Record); !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("transition scan accepted an unproven generation: %v", err)
	}
	if queue, err := settle(); !errors.Is(err, prooferr.ErrUncertainDurability) || queue != (inspectionmaintenance.MaintenanceQueue{}) {
		t.Fatalf("settlement accepted an unproven generation: queue=%+v err=%v", queue, err)
	}
	restore()
	if queue, err := settle(); err != nil || queue.State != inspectionmaintenance.MaintenanceQueueEnded || queue.NumericTaskID == nil || *queue.NumericTaskID != job.ID {
		t.Fatalf("settlement after the proof succeeds = %+v, %v", queue, err)
	}
}

// recordInspectionGhost leaves cooperative lifetime evidence whose worker no
// longer exists and no closure, the state inspection settlement resolves.
func recordInspectionGhost(t *testing.T, store *taskdir.Store, taskID string) {
	t.Helper()
	operation, err := inspectionop.LoadOperationContext(t.Context(), store, taskID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	boot, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	self, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	owner, err := ownerlease.Acquire(t.Context(), t, operation.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	deadline := operation.Deadline()
	_, intentErr := operation.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "inspection-ghost", BootID: boot, Deadline: deadline})
	_, registrationErr := operation.RecordLifetimeRegistrationContext(t.Context(), lifetimefacts.LifetimeRegistrationFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopeID: "inspection-ghost", BootID: boot, Deadline: deadline})
	_, workerErr := operation.RecordLifetimeWorkerContext(t.Context(), lifetimefacts.LifetimeWorkerFacts{PID: 1 << 30, ProcessStart: self.StartToken(), BootID: boot})
	if err = errors.Join(intentErr, registrationErr, workerErr); err != nil {
		t.Fatal(err)
	}
}
