package checkpointcase

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/testsupport/unexpectedexpiry"
	checkpointdescription "github.com/hishamkaram/delegation-layer/internal/workspaces/description/checkpoint"

	"github.com/hishamkaram/delegation-layer/internal/app/workspacepublication"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	workspaceacknowledgement "github.com/hishamkaram/delegation-layer/internal/workspaces/acknowledgement"
	workspacebinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	workspacecheckpoint "github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint"
	checkpointremoval "github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/removal"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	operationlife "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/lifetime"
	workspaceworker "github.com/hishamkaram/delegation-layer/internal/workspaces/worker"
)

// These cases compose the checkpoint coordinator, the production operation
// journals, the fake Pueue supervisor's receipt-before-enqueue submission,
// the in-process checkpoint action over native Git inside a production
// guardian record lifetime, and guardian completion. They do not execute the
// Pueue-launched worker child or a provider.

// beginOrdinary canonicalizes cwd through the existing configuration owner
// and schedules one checkpoint of it.
func (f Fixture) beginOrdinary(t *testing.T, cwd string) string {
	t.Helper()
	_, canonical, err := config.ValidateDirectories(f.Lineage.Store.Root, cwd)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := workspacebinding.OrdinaryCheckpointSelection(canonical)
	if err != nil {
		t.Fatal(err)
	}
	ack, err := workspacecheckpoint.BeginOrdinaryCheckpoint(f.Context(), f.Lineage.Store, f.Options, selection, time.Minute)
	return RequireAcceptedPending(t, "ordinary checkpoint", ack, err)
}

// runHelper performs operationID's checkpoint action exactly as the worker's
// supervised scope does, inside a production guardian record lifetime, then
// runs guardian completion. act=false closes the lifetime with no result.
func (f Fixture) RunHelper(t *testing.T, operationID string, act bool) {
	t.Helper()
	store := f.Lineage.Store
	operation, err := workspaceoperation.LoadOperation(f.Context(), store, operationID)
	if err != nil {
		t.Fatal(err)
	}
	RunLifetime(t, store, operation, func() {
		if act {
			f.PerformAction(t, operation)
		}
	})
	if err = f.harness.Complete(f.Inputs, store, operationID); err != nil {
		t.Fatalf("guardian completion: %v", err)
	}
}

// The fixture owns the operation handle until the guardian's later cleanup
// joins. A helper-scope Fatal/panic must not close records still in use by it.
func RunLifetime(t *testing.T, store *taskdir.Store, operation *workspaceoperation.Operation, live func()) {
	t.Helper()
	t.Cleanup(func() {
		if closeErr := operation.Close(); closeErr != nil {
			t.Error(closeErr)
		}
	})
	operationlife.RunRealGuardianLifetime(t, store, operation, live)
}

func (f Fixture) PerformAction(t *testing.T, operation *workspaceoperation.Operation) {
	t.Helper()
	store := f.Lineage.Store
	var candidate workspace.OperationResult
	workErr, stopErr := execution.RunSupervised(operation.Deadline(), execution.SupervisedOptions{Stopper: unexpectedexpiry.Stopper{}}, func(scope execution.PreflightScope) error {
		var actionErr error
		candidate, actionErr = workspaceworker.RunAction(scope, store, operation, os.Environ())
		return actionErr
	})
	if stopErr != nil {
		t.Fatal(stopErr)
	}
	if workErr != nil {
		// The worker's failure path keeps the known cause in its error.
		if err := workspacepublication.Failure(f.Context(), store, operation, workErr); !errors.Is(err, workErr) {
			t.Fatalf("worker failure was not retained: %v", err)
		}
		return
	}
	if err := workspacepublication.Result(f.Context(), store, operation, candidate); err != nil {
		t.Fatal(err)
	}
}

func (f Fixture) observe(t *testing.T, checkpointID string) checkpointdescription.CheckpointDescription {
	t.Helper()
	description, err := workspacecheckpoint.ObserveCheckpoint(f.Context(), f.Lineage.Store, f.Options, checkpointID)
	if err != nil {
		t.Fatalf("observe checkpoint: %v", err)
	}
	return description
}

func (f Fixture) attempts(t *testing.T, checkpointID string) []checkpointcontract.CheckpointRemovalReference {
	t.Helper()
	original, err := workspaceoperation.LoadOperation(f.Context(), f.Lineage.Store, checkpointID)
	if err != nil {
		t.Fatal(err)
	}
	attempts, attemptsErr := original.CheckpointRemovalAttempts(f.Context())
	if err = errors.Join(attemptsErr, original.Close()); err != nil {
		t.Fatal(err)
	}
	return attempts
}

func (f Fixture) beginRemoval(t *testing.T, checkpointID string) (workspaceacknowledgement.ActionAcknowledgement, error) {
	t.Helper()
	return checkpointremoval.BeginCheckpointRemoval(f.Context(), f.Lineage.Store, f.Options, checkpointID, time.Minute)
}

// RequireAcceptedPending asserts an authorized acknowledgement whose helper
// is still pending, and returns its operation ID.
func RequireAcceptedPending(t *testing.T, action string, ack workspaceacknowledgement.ActionAcknowledgement, err error) string {
	t.Helper()
	if !ack.Authorized() || ack.OperationID() == "" || !errors.Is(err, workspace.ErrPending) {
		t.Fatalf("%s acknowledgement = %+v, %v; want accepted pending", action, ack, err)
	}
	return ack.OperationID()
}

// requireCheckpointRef asserts the described checkpoint's ref names its commit
// in the shared repository.
func (f Fixture) RequireCheckpointRef(t *testing.T, described checkpointdescription.CheckpointDescription) {
	t.Helper()
	if got := f.Lineage.GitIn(t, f.Lineage.Main, "rev-parse", "--verify", described.SnapshotRef); got != described.CommitOID {
		t.Fatalf("checkpoint ref %s names %s, want %s", described.SnapshotRef, got, described.CommitOID)
	}
}

// requireRemoved asserts removalID, the attempts-th attempt, removed the
// checkpoint's owned ref.
func (f Fixture) requireRemoved(t *testing.T, checkpointID, removalID string, attempts uint64) {
	t.Helper()
	removed := f.observe(t, checkpointID)
	if removed.Usable || removed.Removal == nil || removed.Removal.State != checkpointcontract.CheckpointRemoved ||
		removed.Removal.OperationID != removalID || removed.Removal.Attempts != attempts {
		t.Fatalf("removed checkpoint = %+v; want removal %s after %d attempts", removed, removalID, attempts)
	}
	if f.Lineage.GitSucceeds(t, f.Lineage.Main, "rev-parse", "--verify", "--quiet", removed.SnapshotRef) {
		t.Fatal("removal left the owned checkpoint ref")
	}
}
