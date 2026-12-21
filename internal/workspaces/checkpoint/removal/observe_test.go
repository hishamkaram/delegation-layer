package removal

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/controlpath"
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
	checkpointfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operationfiles"
)

var unavailableRuntimeOptions = wssubmission.OperationOptions{Runtime: operationtest.UnavailableRuntime{}}

func observeRemoval(t *testing.T, store *taskdir.Store, original *workspaceoperation.Operation, operationID string) (checkpointdescription.CheckpointDescription, *checkpointdescription.CheckpointRemovalDescription, error) {
	t.Helper()
	return ObserveCheckpointRemoval(t.Context(), store, unavailableRuntimeOptions, original.Request().OperationID, operationID)
}

func requireRemovalDescription(t *testing.T, label string, got *checkpointdescription.CheckpointRemovalDescription, want checkpointdescription.CheckpointRemovalDescription) {
	t.Helper()
	if got == nil || *got != want {
		t.Fatalf("%s removal = %+v, want %+v", label, got, want)
	}
}

// requireRefusedObservation asserts a fault before any current metadata.
func requireRefusedObservation(t *testing.T, current checkpointdescription.CheckpointDescription, err error, cause error) {
	t.Helper()
	if current.ID != "" || err == nil || wspending.PendingError(err) || (cause != nil && !errors.Is(err, cause)) {
		t.Fatalf("observation = %+v, %v; want a concrete %v fault and no current metadata", current, err, cause)
	}
}

func TestObserveCheckpointRemovalHistoricalAttemptReadsCommittedRecordsOnly(t *testing.T) {
	cases := map[string]struct {
		deadline time.Duration
		closed   bool
		state    string
	}{
		"expired pending head": {-time.Second, false, checkpointdescription.CheckpointPending},
		"removed head":         {time.Hour, true, checkpointcontract.CheckpointRemoved},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			history := newRemovalHistory(t, priorUnavailable, time.Now().Add(test.deadline))
			if test.closed {
				checkpointtest.CloseLifetime(t, history.store, history.head, checkpointtest.Native, func() { checkpointtest.RecordWork(t, history.head, nil) })
				if err := qualification.FinalizeCheckpoint(t.Context(), history.store, history.head); err != nil {
					t.Fatal(err)
				}
			}
			current, selected, err := observeRemoval(t, history.store, history.original, priorRemovalID)
			if err != nil || current.Usable {
				t.Fatalf("historical observation = %+v, %v", current, err)
			}
			requireRemovalDescription(t, "selected", selected, checkpointdescription.CheckpointRemovalDescription{OperationID: priorRemovalID, Attempts: 2, State: checkpointcontract.CheckpointUnavailable, ReasonCode: checkpointcontract.CheckpointRemovalNotLaunched})
			requireRemovalDescription(t, "current", current.Removal, checkpointdescription.CheckpointRemovalDescription{OperationID: headRemovalID, Attempts: 2, State: test.state})
			if !test.closed {
				history.requireHeadUntouched(t)
			}
		})
	}
}

// TestObserveCheckpointRemovalStaysBoundToSelectedHead registers B while the
// selected head A is being advanced: A alone is qualified, B is only read.
func TestObserveCheckpointRemovalStaysBoundToSelectedHead(t *testing.T) {
	store := checkpointtest.NewStore(t)
	original := checkpointtest.QualifiedOrdinary(t, store, true)
	first := checkpointtest.OpenRemoval(t, store, original, priorRemovalID, time.Now().Add(-time.Second))
	checkpointtest.RegisterRemoval(t, original, first, 0)
	later := checkpointtest.OpenRemoval(t, store, original, headRemovalID, time.Now().Add(-time.Second))
	var laterAttempt checkpointcontract.CheckpointRemovalReference
	var registerErr error
	register := func() { laterAttempt, _, registerErr = original.RegisterCheckpointRemoval(t.Context(), later, 1) }
	operationtest.SetStoreFault(t, store, &operationtest.LinkedRecordFault{Name: priorRemovalID + "/" + controlpath.UnlaunchedName, Run: register})
	current, selected, err := observeRemoval(t, store, original, priorRemovalID)
	if registerErr != nil || laterAttempt.OperationID != headRemovalID {
		t.Fatalf("registration during advancement = %+v, %v", laterAttempt, registerErr)
	}
	if err != nil {
		t.Fatalf("observation of the selected head = %v", err)
	}
	requireRemovalDescription(t, "selected", selected, checkpointdescription.CheckpointRemovalDescription{OperationID: priorRemovalID, Attempts: 2, State: checkpointcontract.CheckpointUnavailable, ReasonCode: checkpointcontract.CheckpointRemovalNotLaunched})
	requireRemovalDescription(t, "current", current.Removal, checkpointdescription.CheckpointRemovalDescription{OperationID: headRemovalID, Attempts: 2, State: checkpointdescription.CheckpointPending})
	requireRemovalHeadUntouched(t, original, later, laterAttempt)
}

func TestObserveCheckpointRemovalSelectedHeadRuntimeFaultKeepsPendingIdentity(t *testing.T) {
	store := checkpointtest.NewStore(t)
	original := checkpointtest.QualifiedOrdinary(t, store, true)
	checkpointtest.RegisterRemoval(t, original, checkpointtest.OpenRemoval(t, store, original, priorRemovalID, time.Now().Add(time.Hour)), 0)
	current, selected, err := observeRemoval(t, store, original, priorRemovalID)
	requireRefusedObservation(t, current, err, operationtest.ErrUnavailable)
	if !errors.Is(err, workspace.ErrPending) {
		t.Fatalf("unfinished head = %v, want pending joined with the runtime fault", err)
	}
	requireRemovalDescription(t, "selected", selected, checkpointdescription.CheckpointRemovalDescription{OperationID: priorRemovalID, State: checkpointdescription.CheckpointPending})
}

func TestObserveCheckpointRemovalReceiptReadFaultKeepsIdentity(t *testing.T) {
	store := checkpointtest.NewStore(t)
	original := checkpointtest.QualifiedOrdinary(t, store, true)
	removal := checkpointtest.OpenRemoval(t, store, original, priorRemovalID, time.Now().Add(-time.Second))
	checkpointtest.RegisterRemoval(t, original, removal, 0)
	if err := qualification.FinalizeCheckpoint(t.Context(), store, removal); err != nil {
		t.Fatal(err)
	}
	operationfiles.WriteOperationFile(t, store, original.Request().OperationID, "removal-receipt-00000000000000000001.json", []byte("{"))
	current, selected, err := observeRemoval(t, store, original, priorRemovalID)
	requireRefusedObservation(t, current, err, task.ErrEvidenceFault)
	if task.RecordAbsent(err) {
		t.Fatalf("corrupt receipt = %v, want its decode fault, not absence", err)
	}
	requireRemovalDescription(t, "selected", selected, checkpointdescription.CheckpointRemovalDescription{OperationID: priorRemovalID})
}

func TestObserveCheckpointRemovalRefusesUnauthenticatedSelections(t *testing.T) {
	cases := map[string]struct {
		selection func(*testing.T, removalHistory) string
		cause     error
	}{
		"unregistered": {func(t *testing.T, h removalHistory) string {
			return checkpointtest.OpenRemoval(t, h.store, h.original, strings.Repeat("4", 32), time.Now().Add(-time.Second)).Request().OperationID
		}, taskfault.ErrIdentityMismatch},
		"creation": {func(_ *testing.T, h removalHistory) string { return h.original.Request().OperationID }, taskfault.ErrIdentityMismatch},
		"foreign checkpoint": {func(t *testing.T, h removalHistory) string {
			other := checkpointtest.OpenOrdinary(t, h.store, strings.Repeat("8", 32), time.Now().Add(time.Hour))
			foreign := checkpointtest.OpenRemoval(t, h.store, other, strings.Repeat("9", 32), time.Now().Add(-time.Second))
			return checkpointtest.RegisterRemoval(t, other, foreign, 0).OperationID
		}, taskfault.ErrIdentityMismatch},
		"digest mismatch": {func(t *testing.T, h removalHistory) string {
			request := checkpointfixture.CheckpointOperationRequest(h.store, headRemovalID, workspace.OperationCheckpointRemove, "", wsbinding.CheckpointRemovalSubject(h.original), nil, time.Now().Add(-time.Minute))
			data, err := controlrecord.MarshalCanonical(request)
			if err != nil {
				t.Fatal(err)
			}
			operationfiles.WriteOperationFile(t, h.store, headRemovalID, "request.json", data)
			return headRemovalID
		}, taskfault.ErrIdentityMismatch},
		"unknown": {func(*testing.T, removalHistory) string { return strings.Repeat("a", 32) }, nil},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			history := newRemovalHistory(t, priorUnavailable, time.Now().Add(-time.Second))
			current, selected, err := observeRemoval(t, history.store, history.original, test.selection(t, history))
			requireRefusedObservation(t, current, err, test.cause)
			if selected != nil {
				t.Fatalf("unauthenticated selection was described: %+v", selected)
			}
			history.requireHeadUntouched(t)
		})
	}
}

func TestObserveCheckpointRemovalRefusesInvalidHistoryBeforeEffects(t *testing.T) {
	for _, prior := range []string{priorReceiptMissing, priorRemoved, priorNothingToRemove} {
		for _, operationID := range []string{headRemovalID, priorRemovalID} {
			t.Run(prior+"/"+operationID[:1], func(t *testing.T) {
				history := newRemovalHistory(t, prior, time.Now().Add(-time.Second))
				current, selected, err := observeRemoval(t, history.store, history.original, operationID)
				requireRefusedObservation(t, current, err, task.ErrEvidenceFault)
				requireRemovalDescription(t, "selected", selected, checkpointdescription.CheckpointRemovalDescription{OperationID: operationID})
				history.requireHeadUntouched(t)
			})
		}
	}
}

// readValidatedRemovalInventory is the inventory an observer reads and
// validates before it advances that inventory's head.
func readValidatedRemovalInventory(t *testing.T, original *workspaceoperation.Operation) []checkpointcontract.CheckpointRemovalReference {
	t.Helper()
	attempts, err := original.CheckpointRemovalAttempts(t.Context())
	if err == nil {
		err = wsbinding.RequireCheckpointRemovalHistory(t.Context(), original, attempts)
	}
	if err != nil {
		t.Fatal(err)
	}
	return attempts
}

// TestAdvanceCheckpointRemovalHeadHonorsItsSuppliedInventory registers B
// after inventory [A] was read: advancing [A] returns A's immutable receipt
// and leaves B untouched, while advancing a fresh [A,B] advances B.
func TestAdvanceCheckpointRemovalHeadHonorsItsSuppliedInventory(t *testing.T) {
	store := checkpointtest.NewStore(t)
	original := checkpointtest.QualifiedOrdinary(t, store, true)
	first := checkpointtest.OpenRemoval(t, store, original, priorRemovalID, time.Now().Add(-time.Second))
	checkpointtest.RegisterRemoval(t, original, first, 0)
	if err := qualification.FinalizeCheckpoint(t.Context(), store, first); err != nil {
		t.Fatal(err)
	}
	saved := readValidatedRemovalInventory(t, original)
	later := checkpointtest.OpenRemoval(t, store, original, headRemovalID, time.Now().Add(-time.Second))
	laterAttempt := checkpointtest.RegisterRemoval(t, original, later, 1)
	winner, err := original.CheckpointRemovalReceipt(t.Context(), saved[0])
	if err != nil || winner.Status != checkpointcontract.CheckpointUnavailable {
		t.Fatalf("finalized first attempt = %+v, %v", winner, err)
	}
	receipt, err := removalhead.AdvanceHead(t.Context(), store, original, unavailableRuntimeOptions, saved)
	if err != nil || receipt == nil || *receipt != winner {
		t.Fatalf("advancing saved [A] = %+v, %v; want A's stored receipt %+v", receipt, err, winner)
	}
	requireRemovalHeadUntouched(t, original, later, laterAttempt)
	if current, describeErr := checkpointdescription.DescribeLoadedCheckpoint(t.Context(), original); describeErr != nil || current.Removal == nil || current.Removal.OperationID != headRemovalID || current.Removal.State != checkpointdescription.CheckpointPending {
		t.Fatalf("fresh metadata after saved advancement = %+v, %v", current, describeErr)
	}
	receipt, err = removalhead.AdvanceHead(t.Context(), store, original, unavailableRuntimeOptions, readValidatedRemovalInventory(t, original))
	if err != nil || receipt == nil || receipt.Attempt != laterAttempt || receipt.ReasonCode != checkpointcontract.CheckpointRemovalNotLaunched {
		t.Fatalf("advancing fresh [A,B] = %+v, %v; want B qualified", receipt, err)
	}
}
