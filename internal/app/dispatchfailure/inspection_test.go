package dispatchfailure_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/admission/failure"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionproof"
	"github.com/hishamkaram/delegation-layer/internal/admission/inspectionrun"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/pollfixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/runtimefixture"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/stagefixture"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	inspectionfixture "github.com/hishamkaram/delegation-layer/internal/supervisor/testsupport/inspection"

	admissioncleanupfixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/cleanupfixture"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/controlfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/dispatchfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/failureview"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func TestInspectionFailureClassificationWorkerWithoutLocalEvidence(t *testing.T) {
	store := inspectionfixture.NewInspectionStore(t)
	bound, logPath, _ := runtimefixture.NewUncertainGroupSupervisor(t, store.RootID)
	t.Cleanup(func() {
		if closeErr := bound.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	client := runtimefixture.NewObservedInspectionTestClient(t, bound, logPath, inspectioncontract.AdmissionTimeout, nil)
	operation := pollfixture.NewInspectionPollTestOperation(t, store, client)
	claim, err := operation.ClaimSubmissionContext(t.Context(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err = claim.ConsumeInspectionSubmission(); err != nil {
		t.Fatal(err)
	}
	if err = operation.RecordReceiptContext(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	statusPath := filepath.Join(filepath.Dir(logPath), "status.json")
	pollfixture.WriteInspectionPollTestStatus(t, statusPath, operation, true)
	assertNoInspectionStartOrCompletion(t, store, operation)
	facts, _, workerErr := inspectionrun.RunInspection(operation, client, operation.Request().Binding.WorkerExecutable, store.Root, stagefixture.DiscardStageCleanup)
	assertNoInspectionStartOrCompletion(t, store, operation)
	assertInspectionWorkerFailureClassification(t, facts, workerErr)
}

func assertNoInspectionStartOrCompletion(t *testing.T, store *taskdir.Store, operation *inspectionop.Operation) {
	t.Helper()
	if _, _, err := operation.ReadCompletedContext(t.Context()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failure fixture unexpectedly has completion evidence: %v", err)
	}
	control, err := store.OpenInspectionContext(t.Context(), operation.Request().TaskID, false)
	if err != nil {
		t.Fatal(err)
	}
	var start inspectioncontract.StartRecord
	err = controlfixture.Read(control, "start.json", &start)
	closeErr := control.Close()
	if !errors.Is(err, os.ErrNotExist) || closeErr != nil {
		t.Fatalf("failure fixture start evidence err=%v close=%v", err, closeErr)
	}
}

func TestInspectionFailureClassificationRecordedWorkerFailure(t *testing.T) {
	_, operation, job := admissioncleanupfixture.NewCleanupInspectionTestOperation(t, inspectioncontract.ResultUnavailable, false)
	if recordErr := operation.RecordWorkerExitContext(t.Context(), job.ID, false); recordErr != nil {
		t.Fatal(recordErr)
	}
	facts, recorded, terminal, workerErr := inspectionproof.RecordedInspectionFacts(t.Context(), operation)
	if !recorded || !terminal {
		t.Error("persisted independent worker failure was not recognized")
	}
	assertInspectionWorkerFailureClassification(t, facts, workerErr)
}

func TestInspectionFailureClassificationActualProviderUnavailable(t *testing.T) {
	failure := dispatchfailure.Classify(failure.WithStage("inspect-provider", providercontract.ErrProfileUnavailable), "not_created")
	want := failureview.Failure{
		Code: "provider_unavailable", Stage: "inspect-provider", NextAction: "stop_and_report",
		Inspection: &failureview.Inspection{Class: "provider_unavailable", DeadlineState: "unknown"},
	}
	if !reflect.DeepEqual(failure, want) {
		t.Fatalf("genuine provider unavailability changed classification: got=%+v want=%+v", failure, want)
	}
}

func assertInspectionWorkerFailureClassification(t *testing.T, facts json.RawMessage, workerErr error) {
	t.Helper()
	if facts != nil {
		t.Errorf("failed inspection worker produced provider facts: %s", facts)
	}
	if !errors.Is(workerErr, failure.ErrInspectionWorkerUnavailable) || errors.Is(workerErr, providercontract.ErrProfileUnavailable) {
		t.Errorf("worker failure was interpreted as provider unavailability: err=%v want=%v", workerErr, failure.ErrInspectionWorkerUnavailable)
	}
	failure := dispatchfailure.Classify(failure.WithStage("inspect-provider", workerErr), "not_created")
	want := failureview.Failure{
		Code: "provider_preflight_failed", Stage: "inspect-provider", NextAction: "stop_and_report",
		Inspection: &failureview.Inspection{Class: "inspection_worker_failed", DeadlineState: "unknown"},
	}
	if !reflect.DeepEqual(failure, want) {
		t.Errorf("worker failure made an unsupported provider claim: got=%+v want=%+v", failure, want)
	}
}
