package removal

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	removalhead "github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/internal/removal"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/qualification"
	checkpointdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/checkpointtest"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/operationtest"
	wspending "github.com/hishamkaram/delegation-layer/internal/workspaces/pending"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
)

func TestCheckpointRemovalDispositionDerivesFromCandidateAndNativeClosure(t *testing.T) {
	cases := []struct {
		name          string
		withCandidate bool
		stage         string
		status        string
	}{
		{"candidate-native", true, checkpointtest.Native, checkpointcontract.CheckpointRemoved},
		{"no-candidate-native", false, checkpointtest.Native, checkpointcontract.CheckpointNothingToRemove},
		{"candidate-recovered", true, checkpointtest.RegisteredRecovered, checkpointcontract.CheckpointUnavailable},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			store := checkpointtest.NewStore(t)
			original := checkpointtest.QualifiedOrdinary(t, store, test.withCandidate)
			removal := checkpointtest.OpenRemoval(t, store, original, strings.Repeat("2", 32), time.Now().Add(time.Hour))
			attempt := checkpointtest.RegisterRemoval(t, original, removal, 0)
			checkpointtest.CloseLifetime(t, store, removal, test.stage, func() { checkpointtest.RecordWork(t, removal, nil) })
			if err := qualification.FinalizeCheckpoint(t.Context(), store, removal); err != nil {
				t.Fatal(err)
			}
			receipt, err := original.CheckpointRemovalReceipt(t.Context(), attempt)
			if err != nil || receipt.Status != test.status {
				t.Fatalf("removal receipt = %+v, %v; want %s", receipt, err, test.status)
			}
			if test.status == checkpointcontract.CheckpointUnavailable && receipt.ReasonCode != checkpointcontract.CheckpointRemovalResultUnavailable {
				t.Fatalf("recovered removal success reason = %q", receipt.ReasonCode)
			}
			description, err := checkpointdescription.DescribeLoadedCheckpoint(t.Context(), original)
			if err != nil || description.Usable || description.Removal == nil || description.Removal.State != test.status || description.Removal.Attempts != 1 {
				t.Fatalf("described removal = %+v, %v", description, err)
			}
		})
	}
}

func TestCheckpointRemovalLosingRequestNeverRuns(t *testing.T) {
	store := checkpointtest.NewStore(t)
	original := checkpointtest.QualifiedOrdinary(t, store, true)
	winner := checkpointtest.OpenRemoval(t, store, original, strings.Repeat("2", 32), time.Now().Add(time.Hour))
	loser := checkpointtest.OpenRemoval(t, store, original, strings.Repeat("3", 32), time.Now().Add(time.Hour))
	attempt := checkpointtest.RegisterRemoval(t, original, winner, 0)
	if _, _, err := original.RegisterCheckpointRemoval(t.Context(), loser, 0); !errors.Is(err, workspaceoperation.ErrCheckpointRemovalHeadChanged) {
		t.Fatalf("stale registration = %v, want head changed", err)
	}
	if err := wsbinding.ValidateCheckpointAction(t.Context(), store, winner); err != nil {
		t.Fatalf("registered winner = %v", err)
	}
	if err := wsbinding.ValidateCheckpointAction(t.Context(), store, loser); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("unregistered loser = %v, want refusal", err)
	}
	if err := wssubmission.SubmitOperation(t.Context(), store, loser, wssubmission.OperationOptions{Runtime: operationtest.UnavailableRuntime{}}); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("unregistered loser submission = %v, want refusal before any runtime use", err)
	}
	if err := qualification.FinalizeCheckpoint(t.Context(), store, loser); !errors.Is(err, taskfault.ErrIdentityMismatch) {
		t.Fatalf("unregistered loser finalization = %v, want refusal", err)
	}
	if attempts, err := original.CheckpointRemovalAttempts(t.Context()); err != nil || len(attempts) != 1 || attempts[0] != attempt {
		t.Fatalf("attempts after race = %+v, %v", attempts, err)
	}
}

func TestCheckpointRemovalHistoryRequiresEarlierNonSuccessReceipts(t *testing.T) {
	store := checkpointtest.NewStore(t)
	original := checkpointtest.QualifiedOrdinary(t, store, true)
	expired := time.Now().Add(-time.Second)
	first := checkpointtest.OpenRemoval(t, store, original, strings.Repeat("2", 32), expired)
	checkpointtest.RegisterRemoval(t, original, first, 0)
	second := checkpointtest.OpenRemoval(t, store, original, strings.Repeat("3", 32), expired)
	secondAttempt := checkpointtest.RegisterRemoval(t, original, second, 1)
	if _, err := removalhead.Reconcile(t.Context(), store, original, wssubmission.OperationOptions{Runtime: operationtest.UnavailableRuntime{}}); !errors.Is(err, task.ErrEvidenceFault) || wspending.PendingError(err) {
		t.Fatalf("earlier attempt without a receipt = %v, want evidence fault", err)
	}
	requireRemovalHeadUntouched(t, original, second, secondAttempt)
	// A late finalization still records the earlier attempt's own receipt.
	if err := qualification.FinalizeCheckpoint(t.Context(), store, first); err != nil {
		t.Fatal(err)
	}
	head, err := removalhead.Reconcile(t.Context(), store, original, wssubmission.OperationOptions{})
	if err != nil || head.Count != 2 || head.Attempt.OperationID != second.Request().OperationID || head.Receipt == nil || head.Receipt.ReasonCode != checkpointcontract.CheckpointRemovalNotLaunched {
		t.Fatalf("expired head = %+v, %v", head, err)
	}
}

func TestCheckpointRemovalAfterEarlierSuccessIsAnEvidenceFault(t *testing.T) {
	store := checkpointtest.NewStore(t)
	original := checkpointtest.QualifiedOrdinary(t, store, true)
	first := checkpointtest.OpenRemoval(t, store, original, strings.Repeat("2", 32), time.Now().Add(time.Hour))
	checkpointtest.RegisterRemoval(t, original, first, 0)
	checkpointtest.CloseLifetime(t, store, first, checkpointtest.Native, func() { checkpointtest.RecordWork(t, first, nil) })
	if err := qualification.FinalizeCheckpoint(t.Context(), store, first); err != nil {
		t.Fatal(err)
	}
	second := checkpointtest.OpenRemoval(t, store, original, strings.Repeat("3", 32), time.Now().Add(-time.Second))
	secondAttempt := checkpointtest.RegisterRemoval(t, original, second, 1)
	if _, err := removalhead.Reconcile(t.Context(), store, original, wssubmission.OperationOptions{Runtime: operationtest.UnavailableRuntime{}}); !errors.Is(err, task.ErrEvidenceFault) || wspending.PendingError(err) {
		t.Fatalf("attempt after a qualified success = %v, want evidence fault", err)
	}
	requireRemovalHeadUntouched(t, original, second, secondAttempt)
}

func TestCheckpointRemovalRegisteredBeforeEnqueueRedrivesSameRequest(t *testing.T) {
	store := checkpointtest.NewStore(t)
	original := checkpointtest.QualifiedOrdinary(t, store, true)
	removal := checkpointtest.OpenRemoval(t, store, original, strings.Repeat("2", 32), time.Now().Add(time.Hour))
	attempt := checkpointtest.RegisterRemoval(t, original, removal, 0)
	head, err := removalhead.Reconcile(t.Context(), store, original, wssubmission.OperationOptions{Runtime: operationtest.UnavailableRuntime{}})
	if !errors.Is(err, workspace.ErrPending) || !errors.Is(err, operationtest.ErrUnavailable) {
		t.Fatalf("crashed registration = %v, want pending redrive of its own request", err)
	}
	if head.Attempt != attempt || head.Receipt != nil {
		t.Fatalf("redrive selected %+v", head)
	}
	if attempts, attemptsErr := original.CheckpointRemovalAttempts(t.Context()); attemptsErr != nil || len(attempts) != 1 {
		t.Fatalf("redrive registered another attempt: %+v, %v", attempts, attemptsErr)
	}
}
