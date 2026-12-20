// Package checkpointtest builds durable checkpoint histories and native closure fixtures for tests.
package checkpointtest

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/taskdir/testsupport/ownerlease"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimefacts"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	locationcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/location"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	wsclosure "github.com/hishamkaram/delegation-layer/internal/workspaces/closure"
	checkpointfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/checkpoint"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
	operationfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operation"
)

// Checkpoint closure stages over the production operation journal.
const (
	Native              = "registered-native"
	Legacy              = "legacy-previous-boot"
	RegisteredRecovered = "registered-recovered"
	Unregistered        = "unregistered-recovered"
	Unlaunched          = "unlaunched-fence"
)

func NewStore(t *testing.T) *taskdir.Store {
	t.Helper()
	store, _ := operationfixture.NewOperation(t)
	return store
}

func OrdinarySelection() workspace.CheckpointSelection {
	return workspace.CheckpointSelection{Kind: workspace.CheckpointOrdinary, Cwd: "/repo/sub", CwdIdentity: &locationcontract.DirectoryIdentity{Device: 3, Inode: 4}}
}

func OpenCreation(t *testing.T, store *taskdir.Store, operationID, workspaceID string, selection workspace.CheckpointSelection, deadline time.Time) *workspaceoperation.Operation {
	t.Helper()
	subject, err := wsbinding.CheckpointIntentSubject(workspaceID, strings.Repeat("9", 32), selection)
	if err != nil {
		t.Fatal(err)
	}
	request := checkpointfixture.CheckpointOperationRequest(store, operationID, workspace.OperationCheckpoint, workspaceID, subject, &selection, deadline)
	return checkpointfixture.OpenCheckpointOperation(t, store, request)
}

func OpenOrdinary(t *testing.T, store *taskdir.Store, operationID string, deadline time.Time) *workspaceoperation.Operation {
	t.Helper()
	return OpenCreation(t, store, operationID, "", OrdinarySelection(), deadline)
}

func OrdinaryTarget() checkpointcontract.CheckpointTarget {
	source := checkpointfixture.OrdinaryCheckpointFixtureSource("/repo")
	return checkpointcontract.CheckpointTarget{Source: source, CheckoutRoot: source.Root, AdminDir: source.GitDir}
}

// RecordWork publishes what a successful worker leaves: the
// candidate inside the live lifetime, then its successful result.
func RecordWork(t *testing.T, operation *workspaceoperation.Operation, target *checkpointcontract.CheckpointTarget) {
	t.Helper()
	if target != nil {
		if err := operation.RecordCheckpointCandidate(t.Context(), checkpointfixture.CheckpointFixtureCandidate(t, operation, *target)); err != nil {
			t.Fatal(err)
		}
	}
	if err := operation.RecordResult(t.Context(), operationfixture.SucceededResult(operation)); err != nil {
		t.Fatal(err)
	}
}

// CloseLifetime closes operation's lifetime as stage. live runs while
// a worker could still publish evidence.
func CloseLifetime(t *testing.T, store *taskdir.Store, operation *workspaceoperation.Operation, stage string, live func()) {
	t.Helper()
	switch stage {
	case Native:
		operationlife.RunRealGuardianLifetime(t, store, operation, live)
		return
	case Unlaunched:
		if _, err := wsclosure.OperationClosed(t.Context(), operation); err != nil {
			t.Fatal(err)
		}
		return
	case RegisteredRecovered:
		CloseLifetime(t, store, operation, Legacy, live)
		PublishPreviousBootAbsence(t, operation)
		return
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
	facts := lifetimefacts.LifetimeIntentFacts{ScopeKind: lifetimerecord.LifetimeScopeProcessGroup, Assurance: lifetimerecord.LifetimeAssuranceCooperative, ScopePlan: "checkpoint", BootID: "checkpoint-boot", Deadline: operation.Deadline()}
	if _, err = operation.RecordLifetimeIntentContext(t.Context(), facts); err != nil {
		t.Fatal(err)
	}
	if stage == Unregistered {
		if _, err = operation.RecordLifetimeWorkerAbsenceContext(t.Context(), lifetimerecord.LifetimeAbsenceUnregisteredDisposed, facts.BootID); err != nil {
			t.Fatal(err)
		}
		return
	}
	if _, err = operation.RecordLifetimeRegistrationContext(t.Context(), lifetimefacts.LifetimeRegistrationFacts{ScopeKind: facts.ScopeKind, Assurance: facts.Assurance, ScopeID: "checkpoint-scope", BootID: facts.BootID, Deadline: facts.Deadline}); err != nil {
		t.Fatal(err)
	}
	live()
	if _, err = operation.RecordLifetimeTerminationContext(t.Context(), lifetimerecord.LifetimeTerminationPreviousBoot); err != nil {
		t.Fatal(err)
	}
}

func PublishPreviousBootAbsence(t *testing.T, operation *workspaceoperation.Operation) {
	t.Helper()
	owner, err := ownerlease.Acquire(t.Context(), t, operation.AcquireLifetimeOwner)
	if err != nil {
		t.Fatal(err)
	}
	_, absenceErr := operation.RecordLifetimeWorkerAbsenceContext(t.Context(), lifetimerecord.LifetimeAbsencePreviousBoot, "next-checkpoint-boot")
	if err = errors.Join(absenceErr, owner.Release()); err != nil {
		t.Fatal(err)
	}
}

// RequireStoredReceipt asserts receipt is the stored outcome and
// that a checkpointed receipt carries its candidate and exact Wait proof.
func RequireStoredReceipt(t *testing.T, operation *workspaceoperation.Operation, receipt checkpointcontract.CheckpointReceipt) {
	t.Helper()
	if receipt.Status == checkpointcontract.CheckpointCheckpointed && (receipt.Candidate == nil || receipt.WorkerWaitSHA256 == "" || receipt.TerminationSHA256 == "") {
		t.Fatalf("native checkpoint lacks its candidate or exact Wait proof: %+v", receipt)
	}
	if stored, err := operation.CheckpointReceipt(t.Context()); err != nil || stored.Status != receipt.Status || stored.ReasonCode != receipt.ReasonCode {
		t.Fatalf("stored receipt = %+v, %v", stored, err)
	}
}
