package checkpointtest

import (
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"
	wsbinding "github.com/hishamkaram/delegation-layer/internal/workspaces/binding"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/checkpoint/qualification"
	checkpointfixture "github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/checkpoint"
)

// QualifiedOrdinary is a closed creation with its receipt. Without a
// candidate its helper never launched, so it has nothing to remove.
func QualifiedOrdinary(t *testing.T, store *taskdir.Store, withCandidate bool) *workspaceoperation.Operation {
	t.Helper()
	if !withCandidate {
		operation := OpenOrdinary(t, store, strings.Repeat("1", 32), time.Now().Add(-time.Second))
		if receipt, err := qualification.QualifyCheckpoint(t.Context(), store, operation); err != nil || receipt.ReasonCode != checkpointcontract.CheckpointNotLaunched {
			t.Fatalf("unlaunched original = %+v, %v", receipt, err)
		}
		return operation
	}
	operation := OpenOrdinary(t, store, strings.Repeat("1", 32), time.Now().Add(time.Hour))
	target := OrdinaryTarget()
	CloseLifetime(t, store, operation, Native, func() { RecordWork(t, operation, &target) })
	if receipt, err := qualification.QualifyCheckpoint(t.Context(), store, operation); err != nil || receipt.Status != checkpointcontract.CheckpointCheckpointed {
		t.Fatalf("native original = %+v, %v", receipt, err)
	}
	return operation
}

func OpenRemoval(t *testing.T, store *taskdir.Store, original *workspaceoperation.Operation, operationID string, deadline time.Time) *workspaceoperation.Operation {
	t.Helper()
	request := checkpointfixture.CheckpointOperationRequest(store, operationID, workspace.OperationCheckpointRemove, "", wsbinding.CheckpointRemovalSubject(original), nil, deadline)
	return checkpointfixture.OpenCheckpointOperation(t, store, request)
}

func RegisterRemoval(t *testing.T, original, removal *workspaceoperation.Operation, head uint64) checkpointcontract.CheckpointRemovalReference {
	t.Helper()
	attempt, created, err := original.RegisterCheckpointRemoval(t.Context(), removal, head)
	if err != nil || !created {
		t.Fatalf("register removal after %d = %v, %v", head, created, err)
	}
	return attempt
}
