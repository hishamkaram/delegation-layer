package inspectionreplay

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionqueue"
	admissionstagefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	admissionupgradefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/upgradefixture"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	supervisorrunnerrepair "github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestAdmissionInspectionReplayAcceptsAuthorizedManagedSuccessor(t *testing.T) {
	fixture := admissionupgradefixture.NewQueuedInspectionUpgradeFixture(t)
	operation, err := OpenInspectionOperationContext(t.Context(), fixture.Store, fixture.Request, fixture.Binding, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	original := operation.Request()
	claim, err := operation.ClaimSubmissionContext(t.Context(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err = claim.ConsumeInspectionSubmission(); err != nil {
		t.Fatal(err)
	}
	if err = operation.Close(); err != nil {
		t.Fatal(err)
	}

	workerDigest := strings.Repeat("c", 64)
	binding := original.Binding
	binding.WorkerExecutable = fixture.Replacement.NewRunner
	binding.WorkerSHA256 = workerDigest
	if _, err = OpenInspectionOperationContext(t.Context(), fixture.Store, fixture.Request, binding, time.Now()); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("unverified managed successor was accepted: %v", err)
	}

	target, err := supervisorrunnerrepair.PlanQueuedRunnerRepairTarget(fixture.Replacement.NewRunner)
	if err != nil {
		t.Fatal(err)
	}
	if err = supervisorrunnerrepair.AuthorizeQueuedInspectionRunnerUpgrade(t.Context(), fixture.Store, fixture.Replacement, target); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(fixture.OldRunner); err != nil {
		t.Fatal(err)
	}
	operation, err = OpenInspectionOperationContext(t.Context(), fixture.Store, fixture.Request, binding, time.Now().UTC())
	if err != nil {
		t.Fatalf("authorized inspection admission replay failed: %v", err)
	}
	defer func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	replayed := operation.Request()
	if replayed.Binding.WorkerExecutable != original.Binding.WorkerExecutable || replayed.Binding.WorkerSHA256 != original.Binding.WorkerSHA256 {
		t.Fatalf("replay changed immutable worker binding: before=%+v after=%+v", original.Binding, replayed.Binding)
	}
	assertIncompleteInspectionReplayHasNoStartOrCompletion(t, fixture.Store, operation)
	assertClaimedInspectionReplayDoesNotResubmit(t, fixture, operation, binding.WorkerExecutable)
	assertIncompleteInspectionReplayHasNoStartOrCompletion(t, fixture.Store, operation)
}

func assertClaimedInspectionReplayDoesNotResubmit(t *testing.T, fixture admissionupgradefixture.QueuedInspectionUpgradeFixture, operation *inspectionop.Operation, worker string) {
	t.Helper()
	before, err := os.ReadFile(fixture.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = inspectionqueue.SubmitOnce(t.Context(), operation, fixture.Supervisor, worker, fixture.Store.Root, admissionstagefixture.DiscardStageCleanup); err != nil {
		t.Fatalf("already-submitted inspection was not reconciled through its original journal: %v", err)
	}
	after, err := os.ReadFile(fixture.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("already-submitted replay launched another supervisor command: before=%q after=%q", before, after)
	}
}

func assertIncompleteInspectionReplayHasNoStartOrCompletion(t *testing.T, store *taskdir.Store, operation *inspectionop.Operation) {
	t.Helper()
	if _, err := operation.ReceiptContext(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("incomplete replay unexpectedly has a receipt: %v", err)
	}
	if _, _, err := operation.ReadCompletedContext(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("incomplete replay unexpectedly has completion evidence: %v", err)
	}
	control, err := store.OpenInspectionContext(t.Context(), operation.Request().TaskID, false)
	if err != nil {
		t.Fatal(err)
	}
	var start inspectioncontract.StartRecord
	err = readControlRecord(control, "start.json", &start)
	closeErr := control.Close()
	if !errors.Is(err, os.ErrNotExist) || closeErr != nil {
		t.Fatalf("incomplete replay start evidence err=%v close=%v", err, closeErr)
	}
}
