package capture

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"

	guardianclosure "github.com/hishamkaram/delegation-layer/internal/guardian/closure"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/bootid"
	"github.com/hishamkaram/delegation-layer/internal/lifetime/processwatch"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdisposition "github.com/hishamkaram/delegation-layer/internal/task/disposition"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	lifecyclefixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport"
	lifecyclefixturebudgetfixture "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/testsupport/budgetfixture"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	usecontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/use"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	obligationrecord "github.com/hishamkaram/delegation-layer/internal/workspace/resource/obligation"
	wsclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	wsresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	wstaskuse "github.com/hishamkaram/delegation-layer/internal/workspaces/taskuse"
	capturefixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/capture"
	recoveryfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/recovery"
)

func prepareRecoveredCapture(t *testing.T, kind lifetimeclosure.LifetimeClosureKind) (*recoveryfixture.RecoveryFixture, usecontract.Reservation, usecontract.CaptureObligation, string) {
	t.Helper()
	fixture := recoveryfixture.NewRecoveryFixture(t)
	subject := usecontract.Subject{Kind: usecontract.SubjectTask, ID: fixture.Resource.Request().TaskID, SHA256: fixture.Resource.Request().RequestSHA256}
	reservation, err := fixture.Resource.Reserve(t.Context(), subject)
	if err != nil {
		t.Fatal(err)
	}
	if err = fixture.Resource.RecordCaptureObligation(t.Context(), reservation, subject); err != nil {
		t.Fatal(err)
	}
	obligation, err := fixture.Resource.CaptureObligation(t.Context(), reservation.Sequence)
	if err != nil {
		t.Fatal(err)
	}
	operationID := strings.Repeat("d", 32)
	operation := recoveryfixture.OpenRecoveryOperation(t, fixture, operationID, workspace.OperationCapture, subject)
	defer func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	}()
	if _, err = fixture.Resource.AssociateOperation(t.Context(), obligationrecord.CapturePurpose(reservation.Sequence), operation.Request()); err != nil {
		t.Fatal(err)
	}
	seedRecoveredCaptureClosure(t, operation, kind)
	return fixture, reservation, obligation, operationID
}

func seedRecoveredCaptureClosure(t *testing.T, operation *workspaceoperation.Operation, kind lifetimeclosure.LifetimeClosureKind) {
	t.Helper()
	owner, err := ownerlease.Acquire(t.Context(), t, operation.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if releaseErr := owner.Release(); releaseErr != nil {
			t.Error(releaseErr)
		}
	}()
	facts := lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "recovered-capture", BootID: "recovered-capture-boot", Deadline: operation.Deadline()}
	if _, err = operation.RecordLifetimeIntentContext(t.Context(), facts); err != nil {
		t.Fatal(err)
	}
	if kind == lifetimeclosure.LifetimeClosureUnregisteredRecovered {
		_, err = operation.RecordLifetimeWorkerAbsenceContext(t.Context(), lifetimerecord.LifetimeAbsenceUnregisteredDisposed, facts.BootID)
	} else {
		_, err = operation.RecordLifetimeRegistrationContext(t.Context(), lifetimefacts.LifetimeRegistrationFacts{ScopeKind: facts.ScopeKind, Assurance: facts.Assurance, ScopeID: "recovered-capture-scope", BootID: facts.BootID, Deadline: facts.Deadline})
		if err == nil {
			_, err = operation.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationPreviousBoot)
		}
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceCaptureFinalizesRecoveredClosureWithoutNativeWait(t *testing.T) {
	for _, kind := range []lifetimeclosure.LifetimeClosureKind{lifetimeclosure.LifetimeClosureUnregisteredRecovered, lifetimeclosure.LifetimeClosureLegacyPreviousBoot} {
		t.Run(string(kind), func(t *testing.T) {
			fixture, reservation, obligation, operationID := prepareRecoveredCapture(t, kind)
			fixture.Restart(t)
			recoveryfixture.RecoveryUseOwner(t, fixture)
			if err := runWorkspaceCapture(t.Context(), fixture.Store, fixture.Resource, wssubmission.OperationOptions{}, reservation, obligation); err != nil {
				t.Fatal(err)
			}
			receipt, err := fixture.Resource.CaptureReceipt(t.Context(), operationID)
			if err != nil {
				t.Fatal(err)
			}
			wantReason := "capture_result_unavailable"
			if kind == lifetimeclosure.LifetimeClosureUnregisteredRecovered {
				wantReason = "capture_not_launched"
			}
			if receipt.Status != "unavailable" || receipt.ReasonCode != wantReason || receipt.LifetimeClosure != kind {
				t.Fatalf("recovered receipt = %+v", receipt)
			}
			if _, err = fixture.Resource.Reservation(t.Context()); !task.RecordAbsent(err) {
				t.Fatalf("closed capture still holds the reservation: %v", err)
			}
		})
	}
}

func TestWorkspaceCaptureReadFailureKeepsObligationRetryable(t *testing.T) {
	for _, injected := range []error{context.Canceled, context.DeadlineExceeded, errors.New("temporary result read failure"), task.ErrEvidenceFault, taskfault.ErrIdentityMismatch, workspace.ErrPending, errors.Join(wsresult.NewOperationError("", "capture_failed"), context.Canceled), errors.Join(wsresult.ErrOperationResultUnavailable, errors.New("unlock failed"))} {
		t.Run(injected.Error(), func(t *testing.T) { verifyCaptureReadFailure(t, injected) })
	}
}

func verifyCaptureReadFailure(t *testing.T, injected error) {
	t.Helper()
	fixture, reservation, _, operationID := prepareRecoveredCapture(t, lifetimeclosure.LifetimeClosureUnregisteredRecovered)
	operation, err := workspaceoperation.LoadOperation(t.Context(), fixture.Store, operationID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	proof, err := wsclosure.OperationClosed(t.Context(), operation)
	if err != nil {
		t.Fatal(err)
	}
	_, err = recordWorkspaceCapture(t.Context(), fixture.Resource, operation.Request(), reservation, func() (workspace.OperationResult, guardianclosure.ClosureProof, error) {
		return workspace.OperationResult{}, proof, injected
	})
	if !errors.Is(err, injected) {
		t.Fatalf("result read error changed: %v", err)
	}
	if _, err = fixture.Resource.CaptureReceipt(t.Context(), operationID); !task.RecordAbsent(err) {
		t.Fatalf("read failure committed a terminal receipt: %v", err)
	}
	current, err := fixture.Resource.Reservation(t.Context())
	if err != nil || current != reservation {
		t.Fatalf("read failure lost the obligation: %+v, %v", current, err)
	}
}

func TestWorkspacePreviousBootCaptureUsesValidatedResultAcrossRecoveryGap(t *testing.T) {
	for _, stage := range []string{"termination-only", "absence-published", "receipt-before-absence"} {
		t.Run(stage, func(t *testing.T) { verifyPreviousBootCaptureRecovery(t, stage) })
	}
}

func verifyPreviousBootCaptureRecovery(t *testing.T, stage string) {
	t.Helper()
	fixture, reservation, obligation, operationID := prepareRecoveredCapture(t, lifetimeclosure.LifetimeClosureLegacyPreviousBoot)
	operation, err := workspaceoperation.LoadOperation(t.Context(), fixture.Store, operationID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	capturefixture.RecordRecoveredCaptureCandidate(t, fixture, operation)
	seedPreviousBootCaptureGap(t, fixture, operation, stage)
	if err = runWorkspaceCapture(t.Context(), fixture.Store, fixture.Resource, wssubmission.OperationOptions{}, reservation, obligation); err != nil {
		t.Fatal(err)
	}
	receipt, err := fixture.Resource.CaptureReceipt(t.Context(), operationID)
	if err != nil || receipt.Status != "captured" || receipt.Candidate == nil {
		t.Fatalf("previous-boot capture lost a valid result: %+v, %v", receipt, err)
	}
	if stage == "receipt-before-absence" && (receipt.LifetimeClosure != lifetimeclosure.LifetimeClosureLegacyPreviousBoot || receipt.WorkerWaitSHA256 != "") {
		t.Fatal("receipt replay replaced its originally committed closure facts")
	}
	if _, err = fixture.Resource.Reservation(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("captured result retained its reservation: %v", err)
	}
}

func seedPreviousBootCaptureGap(t *testing.T, fixture *recoveryfixture.RecoveryFixture, operation *workspaceoperation.Operation, stage string) {
	t.Helper()
	if stage == "receipt-before-absence" {
		result, proof, resultErr := wsresult.AcceptedOperation(t.Context(), fixture.Store, operation)
		receipt, buildErr := BuildCaptureReceipt(t.Context(), fixture.Resource, operation.Request(), result, proof, resultErr)
		if buildErr != nil {
			t.Fatal(buildErr)
		}
		if err := fixture.Resource.RecordCaptureReceipt(t.Context(), receipt); err != nil {
			t.Fatal(err)
		}
	}
	if stage != "termination-only" {
		owner, ownerErr := ownerlease.Acquire(t.Context(), t, operation.AcquireLifetimeOwner)
		if ownerErr != nil {
			t.Fatal(ownerErr)
		}
		_, absenceErr := operation.RecordLifetimeWorkerAbsenceContext(t.Context(), lifetimerecord.LifetimeAbsencePreviousBoot, "new-capture-boot")
		if err := errors.Join(absenceErr, owner.Release()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestOperatorDispositionDoesNotAuthorizeWorkspaceCapture(t *testing.T) {
	store, td, request := lifecyclefixture.NewAppTestTask(t, false)
	lifecyclefixturebudgetfixture.PrepareAppBudgetRecords(t, td)
	boot, err := bootid.Current()
	if err != nil {
		t.Fatal(err)
	}
	self, err := processwatch.ObserveProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	owner, err := ownerlease.Acquire(t.Context(), t, td.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if closeErr := owner.Release(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	deadline := time.Now().Add(time.Hour)
	_, err = td.RecordLifetimeIntentContext(t.Context(), lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "capture-settlement", BootID: boot, Deadline: deadline})
	if err != nil {
		t.Fatal(err)
	}
	_, err = td.RecordLifetimeRegistrationContext(t.Context(), lifetimefacts.LifetimeRegistrationFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopeID: "capture-settlement", BootID: boot, Deadline: deadline})
	if err != nil {
		t.Fatal(err)
	}
	_, err = td.RecordLifetimeWorkerContext(t.Context(), lifetimefacts.LifetimeWorkerFacts{PID: 1 << 30, ProcessStart: self.StartToken(), BootID: boot})
	if err != nil {
		t.Fatal(err)
	}
	if err = owner.Release(); err != nil {
		t.Fatal(err)
	}
	receipt, err := td.ReadSupervisorReceipt()
	if err != nil {
		t.Fatal(err)
	}
	queue := taskdisposition.OperatorDispositionQueue{NumericTaskID: receipt.NumericTaskID, Label: receipt.Label, Ended: true}
	_, challenge, err := td.PrepareOperatorDispositionContext(t.Context(), queue, processwatch.NativeObservation{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = td.ConfirmOperatorDispositionContext(t.Context(), queue, challenge, processwatch.NativeObservation{})
	if err != nil {
		t.Fatal(err)
	}
	subject, err := wstaskuse.TaskSubject(*request)
	if err != nil {
		t.Fatal(err)
	}
	obligation := usecontract.CaptureObligation{Predecessor: &subject}
	if err = workspaceCapturePredecessorClosed(t.Context(), store, nil, usecontract.Reservation{}, obligation, wssubmission.OperationOptions{}); !errors.Is(err, workspace.ErrPending) {
		t.Fatalf("administrative permission authorized capture: %v", err)
	}
}
