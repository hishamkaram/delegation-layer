package operation

import (
	"errors"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	journaltest "github.com/hishamkaram/delegation-layer/internal/workspace/internal/testsupport"
)

// A changed checkpoint removal head is a verdict on the attempts read: with
// the proof failing, registration returns uncertain durability and no head
// change; once the proof succeeds, the same stale head is the head change.
func TestCheckpointRemovalHeadChangeFollowsItsProof(t *testing.T) {
	store := journaltest.NewCheckpointStore(t)
	original := openCheckpointOperation(t, store, journaltest.OrdinaryCheckpointRequest(store, journaltest.ID('1'), time.Now().Add(time.Hour)))
	first := openCheckpointOperation(t, store, journaltest.RemovalRequest(store, journaltest.ID('2'), original))
	stale := openCheckpointOperation(t, store, journaltest.RemovalRequest(store, journaltest.ID('3'), original))
	if _, _, err := original.RegisterCheckpointRemoval(t.Context(), first, 0); err != nil {
		t.Fatal(err)
	}
	fault := &journaltest.RefuseProofs{Armed: true}
	store.SetFaultInjector(fault)
	t.Cleanup(func() { store.SetFaultInjector(nil) })
	attempt, created, err := original.RegisterCheckpointRemoval(t.Context(), stale, 0)
	fault.Armed = false
	if !errors.Is(err, prooferr.ErrUncertainDurability) || errors.Is(err, ErrCheckpointRemovalHeadChanged) || created || attempt != (checkpointcontract.CheckpointRemovalReference{}) {
		t.Fatalf("stale head over a failed proof = %+v, %t, %v; want uncertain durability and no head change", attempt, created, err)
	}
	if _, _, err = original.RegisterCheckpointRemoval(t.Context(), stale, 0); !errors.Is(err, ErrCheckpointRemovalHeadChanged) || errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("stale head after the proof recovered = %v; want the head change", err)
	}
}
