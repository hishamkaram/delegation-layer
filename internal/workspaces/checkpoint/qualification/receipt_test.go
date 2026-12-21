package qualification_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/qualification"
	wsclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/checkpointtest"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/operationtest"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	wsresult "github.com/hishamkaram/delegation-layer/internal/workspaces/result"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
)

// TestCheckpointSuccessRequiresNativeClosureWhereGenericAcceptanceDoesNot
// pairs the unchanged generic acceptance used by historical capture with the
// strict checkpoint qualifier over the same closure facts and successful
// worker evidence.
func TestCheckpointSuccessRequiresNativeClosureWhereGenericAcceptanceDoesNot(t *testing.T) {
	cases := []struct {
		stage, status, reason string
		kind                  lifetimeclosure.LifetimeClosureKind
		genericErr            error
	}{
		{checkpointtest.Native, checkpointcontract.CheckpointCheckpointed, "", "", nil},
		{checkpointtest.Legacy, checkpointcontract.CheckpointUnavailable, checkpointcontract.CheckpointResultUnavailable, lifetimeclosure.LifetimeClosureLegacyPreviousBoot, nil},
		{checkpointtest.RegisteredRecovered, checkpointcontract.CheckpointUnavailable, checkpointcontract.CheckpointResultUnavailable, "", nil},
		{checkpointtest.Unregistered, checkpointcontract.CheckpointUnavailable, checkpointcontract.CheckpointNotLaunched, lifetimeclosure.LifetimeClosureUnregisteredRecovered, lifetimerecord.ErrLifetimeUnlaunched},
		{checkpointtest.Unlaunched, checkpointcontract.CheckpointUnavailable, checkpointcontract.CheckpointNotLaunched, "", lifetimerecord.ErrLifetimeUnlaunched},
	}
	for _, test := range cases {
		t.Run(test.stage, func(t *testing.T) {
			store := checkpointtest.NewStore(t)
			deadline := time.Now().Add(time.Hour)
			if test.stage == checkpointtest.Unlaunched {
				deadline = time.Now().Add(-time.Second)
			}
			operation := checkpointtest.OpenOrdinary(t, store, strings.Repeat("1", 32), deadline)
			target := checkpointtest.OrdinaryTarget()
			checkpointtest.CloseLifetime(t, store, operation, test.stage, func() { checkpointtest.RecordWork(t, operation, &target) })
			if _, _, err := wsresult.AcceptedOperation(t.Context(), store, operation); !errors.Is(err, test.genericErr) || (test.genericErr == nil && err != nil) {
				t.Fatalf("generic acceptance = %v, want %v", err, test.genericErr)
			}
			receipt, err := qualification.QualifyCheckpoint(t.Context(), store, operation)
			if err != nil {
				t.Fatal(err)
			}
			if receipt.Status != test.status || receipt.ReasonCode != test.reason || receipt.LifetimeClosure != test.kind {
				t.Fatalf("checkpoint receipt = %+v", receipt)
			}
			checkpointtest.RequireStoredReceipt(t, operation, receipt)
		})
	}
}

func TestCheckpointHeldResultBeforeExactWaitStaysPending(t *testing.T) {
	store := checkpointtest.NewStore(t)
	operation := checkpointtest.OpenOrdinary(t, store, strings.Repeat("1", 32), time.Now().Add(time.Hour))
	target := checkpointtest.OrdinaryTarget()
	fixture := operationlife.GuardianWithRealRecords(t, store, operation)
	fixture.Hello(t)
	checkpointtest.RecordWork(t, operation, &target)
	if _, err := qualification.QualifyCheckpoint(t.Context(), store, operation); !wspending.PendingError(err) {
		t.Fatalf("live checkpoint with a result = %v, want pending", err)
	}
	if _, err := operation.CheckpointReceipt(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("pending checkpoint published a receipt: %v", err)
	}
	fixture.RunCommand(t)
	fixture.CloseTask(t)
	fixture.ReleaseWorker()
	if err := fixture.WaitRun(t); err != nil {
		t.Fatal(err)
	}
	if receipt, err := qualification.QualifyCheckpoint(t.Context(), store, operation); err != nil || receipt.Status != checkpointcontract.CheckpointCheckpointed {
		t.Fatalf("closed native checkpoint = %+v, %v", receipt, err)
	}
}

func TestCheckpointReceiptStoredFirstSurvivesChangedClosureFacts(t *testing.T) {
	store := checkpointtest.NewStore(t)
	operation := checkpointtest.OpenOrdinary(t, store, strings.Repeat("1", 32), time.Now().Add(time.Hour))
	target := checkpointtest.OrdinaryTarget()
	checkpointtest.CloseLifetime(t, store, operation, checkpointtest.Legacy, func() { checkpointtest.RecordWork(t, operation, &target) })
	first, err := qualification.QualifyCheckpoint(t.Context(), store, operation)
	if err != nil || first.LifetimeClosure != lifetimeclosure.LifetimeClosureLegacyPreviousBoot {
		t.Fatalf("termination-only receipt = %+v, %v", first, err)
	}
	checkpointtest.PublishPreviousBootAbsence(t, operation)
	_, proof, err := wsresult.AcceptedOperation(t.Context(), store, operation)
	if err != nil || wsclosure.ReceiptEvidence(proof).Kind == first.LifetimeClosure {
		t.Fatalf("absence did not change the recomputed closure facts: %v, %v", proof.Kind(), err)
	}
	second, err := qualification.QualifyCheckpoint(t.Context(), store, operation)
	if err != nil || second != first {
		t.Fatalf("stored receipt was not authoritative: %+v, %v; want %+v", second, err, first)
	}
}

func TestCheckpointReceiptConcurrentFinalizersConvergeOnStoredWinner(t *testing.T) {
	store := checkpointtest.NewStore(t)
	operation := checkpointtest.OpenOrdinary(t, store, strings.Repeat("1", 32), time.Now().Add(time.Hour))
	target := checkpointtest.OrdinaryTarget()
	checkpointtest.CloseLifetime(t, store, operation, checkpointtest.Native, func() { checkpointtest.RecordWork(t, operation, &target) })
	const callers = 6
	receipts, errs := make([]checkpointcontract.CheckpointReceipt, callers), make([]error, callers)
	done := make(chan struct{}, callers)
	for index := range callers {
		go func() {
			receipts[index], errs[index] = qualification.QualifyCheckpoint(t.Context(), store, operation)
			done <- struct{}{}
		}()
	}
	for range callers {
		<-done
	}
	stored, err := operation.CheckpointReceipt(t.Context())
	if err != nil || stored.Status != checkpointcontract.CheckpointCheckpointed {
		t.Fatalf("stored winner = %+v, %v", stored, err)
	}
	for index := range callers {
		if errs[index] != nil || receipts[index].Status != stored.Status || *receipts[index].Candidate != *stored.Candidate {
			t.Fatalf("caller %d = %+v, %v; want stored winner", index, receipts[index], errs[index])
		}
	}
}

func TestCheckpointReceiptLinkedWinnerWithCleanupFaultFailsThenConverges(t *testing.T) {
	store := checkpointtest.NewStore(t)
	operation := checkpointtest.OpenOrdinary(t, store, strings.Repeat("1", 32), time.Now().Add(time.Hour))
	target := checkpointtest.OrdinaryTarget()
	checkpointtest.CloseLifetime(t, store, operation, checkpointtest.Native, func() { checkpointtest.RecordWork(t, operation, &target) })
	injected := errors.New("injected receipt stage cleanup fault")
	store.SetFaultInjector(&operationtest.LinkedRecordFault{Name: "checkpoint-receipt.json", Err: injected})
	if _, err := qualification.QualifyCheckpoint(t.Context(), store, operation); !errors.Is(err, injected) {
		t.Fatalf("linked receipt with cleanup fault = %v, want the complete fault", err)
	}
	store.SetFaultInjector(nil)
	stored, err := operation.CheckpointReceipt(t.Context())
	if err != nil || stored.Status != checkpointcontract.CheckpointCheckpointed {
		t.Fatalf("linked winner = %+v, %v", stored, err)
	}
	if again, againErr := qualification.QualifyCheckpoint(t.Context(), store, operation); againErr != nil || again.Status != stored.Status || *again.Candidate != *stored.Candidate {
		t.Fatalf("clean call did not converge on the stored winner: %+v, %v", again, againErr)
	}
}

func TestCheckpointQualifiedSuccessWithoutCandidateIsAnEvidenceFault(t *testing.T) {
	store := checkpointtest.NewStore(t)
	operation := checkpointtest.OpenOrdinary(t, store, strings.Repeat("1", 32), time.Now().Add(time.Hour))
	checkpointtest.CloseLifetime(t, store, operation, checkpointtest.Native, func() { checkpointtest.RecordWork(t, operation, nil) })
	if _, err := qualification.QualifyCheckpoint(t.Context(), store, operation); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("success without a durable candidate = %v, want evidence fault", err)
	}
	if _, err := operation.CheckpointReceipt(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("inconsistent evidence produced a receipt: %v", err)
	}
}
