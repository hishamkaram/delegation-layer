package resource

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/attachment"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/checkpointfixture"
	"github.com/hishamkaram/delegation-layer/internal/workspace/resource/internal/journalfixture"
)

func TestResourceOperationReferencesAttachOnlyManagedCheckpoints(t *testing.T) {
	store, resource, request := journalfixture.Open(t, EstablishResource)
	defer journalfixture.Close(t, resource)
	deadline := time.Now().Add(time.Hour)
	managed := journaltest.CheckpointBaseRequest(store, journaltest.ID('1'), contract.OperationCheckpoint, deadline)
	managed.WorkspaceID, managed.Checkpoint = request.WorkspaceID, &contract.CheckpointSelection{Kind: contract.CheckpointManaged}
	if err := resource.RecordOperation(t.Context(), managed); err != nil {
		t.Fatalf("managed checkpoint reference refused: %v", err)
	}
	reference := contract.OperationReference{SchemaVersion: task.SchemaVersion, WorkspaceID: request.WorkspaceID, OperationID: managed.OperationID, Kind: contract.OperationCheckpoint}
	journaltest.AssertRecordBytes(t, filepath.Join(store.Root, "workspaces", request.WorkspaceID, attachment.Name(managed.OperationID)), reference)
	if ids, err := resource.OperationIDs(t.Context()); err != nil || !slices.Equal(ids, []string{managed.OperationID}) {
		t.Fatalf("operation ids=%v err=%v", ids, err)
	}

	otherWorkspace := managed
	otherWorkspace.OperationID, otherWorkspace.WorkspaceID = journaltest.ID('2'), journaltest.ID('9')
	ordinary := journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('3'), deadline)
	original := checkpointfixture.Open(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('4'), deadline))
	removal := journaltest.RemovalRequest(store, journaltest.ID('5'), original)
	for name, refused := range map[string]contract.OperationRequest{"other workspace": otherWorkspace, "ordinary": ordinary, "removal": removal} {
		if err := resource.RecordOperation(t.Context(), refused); !errors.Is(err, taskfault.ErrIdentityMismatch) {
			t.Fatalf("%s checkpoint reference error=%v", name, err)
		}
	}
	forged := contract.OperationReference{SchemaVersion: task.SchemaVersion, WorkspaceID: request.WorkspaceID, OperationID: removal.OperationID, Kind: contract.OperationCheckpointRemove}
	if _, err := resource.control.PutContext(t.Context(), attachment.Name(removal.OperationID), forged); err != nil {
		t.Fatal(err)
	}
	if _, err := resource.OperationIDs(t.Context()); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("forged removal reference error=%v", err)
	}
}
