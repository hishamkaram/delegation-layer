package terminalfixture

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"
	admissioneventfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/eventfixture"
	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	admissionsupervisorfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/supervisorfixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queuestatus "github.com/hishamkaram/delegation-layer/internal/pueue/protocol/status"
	supervisorcleanup "github.com/hishamkaram/delegation-layer/internal/supervisor/cleanup"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/testutil/hanglimit"
)

func WaitForPrivateTerminalEventRetirement(t *testing.T, ctx context.Context, supervisor *pueue.Client, id int64) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		_, found, err := supervisor.ReadPrivateTerminalEvent(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if !found {
			WaitForPrivateQueueMaintenanceIdle(t, ctx, supervisor)
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("accepted terminal event was not retired: %v", ctx.Err())
		case <-ticker.C:
		}
	}
}

func WaitForPrivateQueueMaintenanceIdle(t *testing.T, ctx context.Context, supervisor *pueue.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, hanglimit.Duration)
	defer cancel()
	stateRoot := filepath.Dir(filepath.Dir(supervisor.Binding().ConfigPath))
	journalPath := filepath.Join(stateRoot, ".supervisor", "queue-maintenance.json")
	failMaintenanceWait := func(stage string, waitErr error) {
		journal, journalErr := os.ReadFile(journalPath)
		t.Fatalf("private queue maintenance %s: %v journal=%q journal_error=%v", stage, waitErr, journal, journalErr)
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		pending, err := pueue.PrivateQueueMaintenanceRetryNeededContext(ctx, stateRoot)
		if err != nil {
			failMaintenanceWait("retry-state check failed", err)
		}
		if !pending {
			if err = pueue.WaitForPrivateQueueMaintenanceIdle(ctx, stateRoot); err != nil {
				failMaintenanceWait("owner handoff failed", err)
			}
			return
		}
		select {
		case <-ctx.Done():
			failMaintenanceWait("did not become idle", ctx.Err())
		case <-ticker.C:
		}
	}
}

func NewRecordedTerminalCleanupFixture(t *testing.T, evidence supervisorcleanup.InspectionEvidence) (*taskdir.Store, *inspectionop.Operation, *pueue.Client, queuestatus.Job) {
	t.Helper()
	store := supervisorfixtureinspection.NewInspectionStore(t)
	supervisor, _, _ := admissionsupervisorfixture.NewTerminalEventInspectionSupervisorWithEnvironment(t, store, evidence)
	operation, job := admissioncleanupfixture.NewTerminalInspectionCleanupOperation(t, store, supervisor, inspectioncontract.ResultEligible, true)
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	if err := operation.RecordReceiptContext(t.Context(), job.ID); err != nil {
		t.Fatal(err)
	}
	admissioneventfixture.WriteTerminalEventStatus(t, store, job, admissioneventfixture.TerminalEventDoneState(true))
	if err := supervisor.RegisterPrivateTerminalEvent(t.Context(), job.ID); err != nil {
		t.Fatal(err)
	}
	return store, operation, supervisor, job
}
