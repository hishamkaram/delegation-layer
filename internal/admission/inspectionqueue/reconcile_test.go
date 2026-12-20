package inspectionqueue

import (
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/internal/observationproof"
	admissionpollfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	admissionruntimefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	admissionstagefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/pueue"
	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/pueue/queueobservation"
	supervisorfixtureinspection "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
)

func TestReconcileInspectionStashedRaceCommitsAdvancedObservation(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	operation := admissionpollfixture.NewInspectionPollTestOperation(t, store, bound)
	claim, err := operation.ClaimSubmission(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err = claim.ConsumeInspectionSubmission(); err != nil {
		t.Fatal(err)
	}
	statusPath := filepath.Join(filepath.Dir(logPath), "status.json")
	admissionpollfixture.WriteInspectionPollTestState(t, statusPath, operation, map[string]any{
		"Stashed": map[string]any{"enqueue_at": nil},
	})
	client := admissionpollfixture.NewClient(t, bound, logPath, stagedInspectionRaceObserver(t, operation, statusPath))
	commits := 0
	observation, err := Reconcile(
		t.Context(),
		operation,
		client,
		operation.Request().SupervisorIdentity(),
		countRunningInspectionCommit(t, &commits),
		admissionstagefixture.DiscardStageCleanup,
	)
	if err != nil || !observation.Matched || observation.Job.State != queueprotocol.StateRunning || commits != 1 {
		t.Fatalf("staged race lost advanced observation: observation=%+v commits=%d err=%v", observation, commits, err)
	}
	receipt, err := operation.ReceiptContext(t.Context())
	if err != nil || receipt.NumericTaskID == nil || *receipt.NumericTaskID != 7 {
		t.Fatalf("staged race lost durable receipt: receipt=%+v err=%v", receipt, err)
	}
}

// A Stashed status can already be stale by the time it reaches the launch
// check. A proven closure refuses a new enqueue and still permits replay.
func TestInspectionStashedObservationKeepsProvenTerminalFacts(t *testing.T) {
	store := supervisorfixtureinspection.NewInspectionStore(t)
	bound, logPath, _ := admissionruntimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	operation := admissionpollfixture.NewInspectionPollTestOperationAtWithOwnership(t, store, bound, time.Now().UTC(), taskmeta.RunnerOwnershipManaged)
	identity := operation.Request().SupervisorIdentity()
	admissionpollfixture.WriteInspectionPollTestState(t, filepath.Join(filepath.Dir(logPath), "status.json"), operation, map[string]any{
		"Stashed": map[string]any{"enqueue_at": nil},
	})
	client := admissionpollfixture.NewClient(t, bound, logPath, nil)
	staged, err := client.ReconcileInspection(t.Context(), identity)
	if err != nil || !staged.Matched || staged.Job.State != queueprotocol.StateStashed {
		t.Fatalf("expected stashed row, got %v, %v", staged.Job.State, err)
	}
	admissionpollfixture.Complete(t, operation)
	admissionpollfixture.CompleteInspectionPollTestLifetime(t, operation, lifetimerecord.LifetimeTerminationCompleted)
	_, err = recoverStagedInspectionObservation(t.Context(), operation, client, staged, nil, admissionstagefixture.DiscardStageCleanup)
	if !errors.Is(err, task.ErrTerminalTask) {
		t.Fatalf("expected a terminal launch refusal, got %v", err)
	}
	facts, _, terminal, err := observationproof.AfterObservation(t.Context(), operation, err)
	if err != nil || !terminal || string(facts) != "{\"eligible\":true}\n" {
		t.Fatalf("terminal refusal hid recorded facts: %s, %t, %v", facts, terminal, err)
	}
	admissionpollfixture.RequireCommandCount(t, logPath, 1)
}

func stagedInspectionRaceObserver(t *testing.T, operation *inspectionop.Operation, statusPath string) func(queueprotocol.CommandEvent) {
	t.Helper()
	var once sync.Once
	return func(event queueprotocol.CommandEvent) {
		if event.Stage != "completed" || !slices.Contains(event.Argv, "status") ||
			!slices.Contains(event.Argv, "label="+operation.Request().SupervisorIdentity().Label()) {
			return
		}
		once.Do(func() {
			if err := operation.RecordReceiptContext(t.Context(), 7); err != nil {
				t.Error(err)
				return
			}
			admissionpollfixture.WriteInspectionPollTestStatus(t, statusPath, operation, false)
		})
	}
}

func countRunningInspectionCommit(t *testing.T, calls *int) pueue.InspectionObservationCommit {
	t.Helper()
	return func(candidate queueobservation.InspectionObservation) error {
		(*calls)++
		if candidate.Job.ID != 7 || candidate.Job.State != queueprotocol.StateRunning {
			t.Fatalf("advanced commit received %+v", candidate)
		}
		return nil
	}
}
