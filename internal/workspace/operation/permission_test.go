package operation

import (
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
)

func TestOperationReceiptReplayDoesNotGrantCurrentLaunchPermission(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	operation := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), time.Now().Add(-time.Second)))
	if err := operation.CheckLaunchPermission(t.Context()); err != nil {
		t.Fatalf("open permission = %v", err)
	}
	if err := operation.RecordReceipt(t.Context(), 7); err != nil {
		t.Fatal(err)
	}
	if _, err := operation.SealLifetimeUnlaunchedContext(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := operation.RecordReceipt(t.Context(), 7); err != nil {
		t.Fatalf("historical receipt replay = %v", err)
	}
	if err := operation.CheckLaunchPermission(t.Context()); !errors.Is(err, lifetimerecord.ErrLifetimeUnlaunched) {
		t.Fatalf("fenced permission = %v, want no-launch fence", err)
	}
	if err := operation.RecordReceipt(t.Context(), 8); !errors.Is(err, task.ErrEvidenceFault) {
		t.Fatalf("conflicting historical receipt = %v", err)
	}
	if receipt, err := operation.Receipt(t.Context()); err != nil || receipt.NumericTaskID != 7 {
		t.Fatalf("receipt changed after refusal: %+v, %v", receipt, err)
	}
}
