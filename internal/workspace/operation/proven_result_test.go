package operation

import (
	"testing"
	"time"

	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
)

// An acting reader that verified a valid existing record and then failed to
// prove it returns uncertain durability and no record; a retry repeats the
// proof, and once the proof succeeds it returns the record. The fixtures
// cover every reader that returns its value through ReadValue or LockedValue.
func TestActingReadersReturnNoRecordBesideAFailedProof(t *testing.T) {
	t.Run("checkpoint", func(t *testing.T) {
		journaltest.RequireReadersProveTheirRecord(t, checkpointReaders(t))
	})
}

// checkpointReaders seeds a qualified checkpoint with its submission guard
// and queue receipt, and one removal attempt with its receipt.
func checkpointReaders(t *testing.T) journaltest.ProvenReaders {
	t.Helper()
	store := journaltest.NewCheckpointStore(t)
	ctx := t.Context()
	original := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), time.Now().Add(time.Hour)))
	if _, err := original.SubmissionPermit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := original.RecordReceipt(ctx, 7); err != nil {
		t.Fatal(err)
	}
	candidate := journaltest.CheckpointCandidate(t, original)
	if err := original.RecordCheckpointCandidate(ctx, candidate); err != nil {
		t.Fatal(err)
	}
	if err := original.RecordCheckpointReceipt(ctx, journaltest.CheckpointedReceipt(original, candidate)); err != nil {
		t.Fatal(err)
	}
	removal := openCheckpointOperation(t, store, journaltest.RemovalRequest(store, journaltest.ID('2'), original))
	attempt, _, err := original.RegisterCheckpointRemoval(ctx, removal, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err = original.RecordCheckpointRemovalReceipt(ctx, removal, removalReceiptForTest(removal, attempt.Sequence, checkpointcontract.CheckpointRemoved)); err != nil {
		t.Fatal(err)
	}
	return journaltest.ProvenReaders{Store: store, Readers: map[string]func() (any, error){
		"Receipt":                  func() (any, error) { return original.Receipt(ctx) },
		"SubmissionClaimed":        func() (any, error) { return original.SubmissionClaimed(ctx) },
		"CheckpointCandidate":      func() (any, error) { return original.CheckpointCandidate(ctx) },
		"CheckpointReceipt":        func() (any, error) { return original.CheckpointReceipt(ctx) },
		"CheckpointRemovalReceipt": func() (any, error) { return original.CheckpointRemovalReceipt(ctx, attempt) },
	}}
}
