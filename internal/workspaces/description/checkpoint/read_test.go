package checkpoint

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func TestDescribeCheckpointDoesNotRecoverExpiredPendingWork(t *testing.T) {
	store, _, pending := checkpointInventory(t)
	observed, err := DescribeCheckpoint(t.Context(), store, pending.Request().OperationID)
	if err != nil {
		t.Fatal(err)
	}
	if observed.State != CheckpointPending || observed.Usable {
		t.Fatalf("pending checkpoint became usable: %+v", observed)
	}
	if _, err := pending.ReadLifetimeUnlaunchedContext(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("description fenced or recovered checkpoint: %v", err)
	}
	if _, err := pending.CheckpointReceipt(t.Context()); !task.RecordAbsent(err) {
		t.Fatalf("description qualified checkpoint: %v", err)
	}
}
