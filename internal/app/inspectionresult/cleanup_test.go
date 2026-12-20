package inspectionresult_test

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	admissioninspectionproof "github.com/hishamkaram/delegation-layer/internal/admission/inspectionproof"
	"github.com/hishamkaram/delegation-layer/internal/admission/testsupport/workerfixture"
	guardiansetup "github.com/hishamkaram/delegation-layer/internal/guardian/setup"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"

	"github.com/hishamkaram/delegation-layer/internal/app/inspectionresult"

	commandoutput "github.com/hishamkaram/delegation-layer/internal/app/output"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/guardian/testsupport"
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// completionPublicationFault fails the completion record's staged cleanup
// once, after it is linked, and with refuseLink refuses every completion
// link, so neither the completion nor its repair can publish.
type completionPublicationFault struct {
	faultfixture.BaseFaultInjector
	refuseLink bool
	cleaned    bool
}

func (f *completionPublicationFault) OnCleanupDestination(destination, _ string) error {
	if f.cleaned || filepath.Base(destination) != "completion.json" {
		return nil
	}
	f.cleaned = true
	return errors.New("injected completion stage cleanup failure")
}

func (f *completionPublicationFault) OnLink(_, destination string) error {
	if f.refuseLink && filepath.Base(destination) == "completion.json" {
		return errors.New("injected completion link failure")
	}
	return nil
}

// A managed inspection worker whose eligible completion is durable beside a
// stage cleanup failure exits successfully and reports the cleanup; its
// guardian records a successful Wait and admission accepts the eligible
// facts. A completion that cannot publish still fails the worker, the Wait
// and admission.
func TestInspectionCompletionCleanupReachesAdmissionThroughGuardianWait(t *testing.T) {
	t.Run("durable pair with cleanup diagnostic", func(t *testing.T) {
		operation, reported, workerErr := completeManagedInspectionUnderFault(t, &completionPublicationFault{})
		if workerErr != nil || len(reported) != 1 || !strings.Contains(reported[0].Error(), "task.ErrStageCleanup") {
			t.Fatalf("worker over a durable pair = %v (reported %v); want success with one cleanup diagnostic", workerErr, reported)
		}
		if runErr := runManagedInspectionGuardian(t, operation, workerErr); runErr != nil {
			t.Fatalf("guardian Wait over a successful worker = %v", runErr)
		}
		facts, recorded, terminal, err := admissioninspectionproof.RecordedInspectionFacts(t.Context(), operation)
		if err != nil || !recorded || !terminal || strings.TrimSpace(string(facts)) != `{"eligible":true}` {
			t.Fatalf("admission over a durable pair = facts %s, recorded %t, terminal %t, err %v; want eligible facts", facts, recorded, terminal, err)
		}
	})
	t.Run("unpublished completion", func(t *testing.T) {
		operation, reported, workerErr := completeManagedInspectionUnderFault(t, &completionPublicationFault{refuseLink: true})
		if workerErr == nil || len(reported) != 0 {
			t.Fatalf("worker over an unpublished completion = %v (reported %v); want a failed worker", workerErr, reported)
		}
		if runErr := runManagedInspectionGuardian(t, operation, workerErr); runErr == nil {
			t.Fatal("guardian Wait over a failed worker succeeded")
		}
		facts, _, _, err := admissioninspectionproof.RecordedInspectionFacts(t.Context(), operation)
		if !errors.Is(err, admissionfailure.ErrInspectionWorkerUnavailable) || facts != nil {
			t.Fatalf("admission over an unpublished completion = facts %s, err %v; want worker unavailable", facts, err)
		}
	})
}

// completeManagedInspectionUnderFault runs the worker's eligible completion
// of a started managed inspection with fault installed, returning the
// worker's result and the diagnostics it reported.
func completeManagedInspectionUnderFault(t *testing.T, fault *completionPublicationFault) (*inspectionop.Operation, []error, error) {
	t.Helper()
	created := time.Now().UTC()
	store, operation := workerfixture.NewInspectionWorkerOperationWithExitProof(t, created, metarecord.RunnerOwnershipManaged, inspectioncontract.WorkerExitProofGuardianWaitV1)
	startManagedInspection(t, operation, created.Add(time.Second))
	store.SetFaultInjector(fault)
	defer store.SetFaultInjector(nil)
	var reported []error
	workerErr := inspectionresult.CompleteEligible(t.Context(), operation, json.RawMessage(`{"eligible":true}`), created.Add(2*time.Second), func(err error) { reported = append(reported, err) })
	if !fault.cleaned && !fault.refuseLink {
		t.Fatal("completion stage cleanup was never reached")
	}
	return operation, reported, workerErr
}

// runManagedInspectionGuardian runs the inspection's guardian over a worker
// that returned workerErr: the runner exits nonzero exactly when the worker
// returns an error, and the guardian's Wait observes that exit.
func runManagedInspectionGuardian(t *testing.T, operation *inspectionop.Operation, workerErr error) error {
	t.Helper()
	request := operation.Request()
	fixture := testsupport.NewRecordFixture(t, request.RootID, request.TaskID, lifetimerecord.LifetimeOwnerInspection, operation.Deadline(), operation,
		func(ctx context.Context) (guardiansetup.Owner, error) { return operation.AcquireLifetimeOwner(ctx) }, nil)
	if workerErr != nil {
		fixture.SetWorkerWaitError(workerErr)
	}
	fixture.Hello(t)
	fixture.CloseTask(t)
	fixture.ReleaseWorker()
	return fixture.WaitRun(t)
}

// startManagedInspection claims and consumes the start of a managed
// inspection at started and records its supervisor receipt, as its worker
// does.
func startManagedInspection(t *testing.T, operation *inspectionop.Operation, started time.Time) {
	t.Helper()
	start, err := operation.ClaimStart(started)
	if err != nil {
		t.Fatal(err)
	}
	if err = start.Consume(); err != nil {
		t.Fatal(err)
	}
	if err = operation.RecordReceipt(42); err != nil {
		t.Fatal(err)
	}
}

// failedCompletionCase is one failure completer of a started inspection and
// the stage its worker must report.
type failedCompletionCase struct {
	name     string
	stage    string
	open     func(*testing.T, time.Time) (*taskdir.Store, *inspectionop.Operation)
	complete func(context.Context, *inspectionop.Operation, func(error)) error
}

func managedInspectionOperation(t *testing.T, created time.Time) (*taskdir.Store, *inspectionop.Operation) {
	return workerfixture.NewInspectionWorkerOperationWithExitProof(t, created, metarecord.RunnerOwnershipManaged, "")
}

func successorInspectionOperation(t *testing.T, created time.Time) (*taskdir.Store, *inspectionop.Operation) {
	return workerfixture.NewSuccessorInspectionWorkerOperation(t, created, taskspec.PriorSession{Provider: config.ProviderFixture, ConversationID: "prior-session", PredecessorTaskID: strings.Repeat("b", 32)})
}

func failedCompletionCases() []failedCompletionCase {
	return []failedCompletionCase{
		{
			name: "settled run failure", stage: "run-inspection", open: managedInspectionOperation,
			complete: func(ctx context.Context, operation *inspectionop.Operation, report func(error)) error {
				return inspectionresult.SettleFailure(ctx, operation, errors.New("injected run failure"), nil, report)
			},
		},
		{
			name: "completion at expiry", stage: "inspection-expired", open: managedInspectionOperation,
			complete: func(ctx context.Context, operation *inspectionop.Operation, report func(error)) error {
				return inspectionresult.CompleteFailure(ctx, operation, "inspection-expired", report)
			},
		},
		{
			name: "pruned predecessor", stage: inspectionresult.PredecessorPrunedStage, open: successorInspectionOperation,
			complete: inspectionresult.CompletePredecessorRefusal,
		},
	}
}

// A failure completion durable beside only a staged-cleanup fault reports
// that cleanup once and keeps the worker's original failing stage, rather
// than relabelling the failure as a failed completion; its unavailable
// result and completion stay durable.
func TestFailedInspectionCompletionKeepsItsStageBesideACleanupDiagnostic(t *testing.T) {
	for _, testCase := range failedCompletionCases() {
		t.Run(testCase.name, func(t *testing.T) {
			created := time.Now().UTC()
			store, operation := testCase.open(t, created)
			startManagedInspection(t, operation, created)
			fault := &completionPublicationFault{}
			store.SetFaultInjector(fault)
			var reported []error
			workerErr := testCase.complete(t.Context(), operation, func(err error) { reported = append(reported, err) })
			store.SetFaultInjector(nil)
			if !fault.cleaned || len(reported) != 1 || !strings.Contains(reported[0].Error(), "task.ErrStageCleanup") {
				t.Fatalf("failure completion = %v, reported %v (cleanup fault fired %t); want one cleanup diagnostic", workerErr, reported, fault.cleaned)
			}
			var stderr strings.Builder
			if code := commandoutput.CLIError(&stderr, inspectionresult.Public(workerErr), 1); code != 1 || !strings.Contains(stderr.String(), "stage="+testCase.stage) || errors.Is(workerErr, prooferr.ErrUncertainDurability) {
				t.Fatalf("worker failure = exit %d, stderr %q, err %v; want exit 1 at stage %s", code, stderr.String(), workerErr, testCase.stage)
			}
			if result, _, err := operation.ReadCompletedContext(t.Context()); err != nil || result.Reason != inspectioncontract.ResultUnavailable {
				t.Fatalf("durable failure completion = %+v, %v; want an unavailable result", result, err)
			}
		})
	}
}
