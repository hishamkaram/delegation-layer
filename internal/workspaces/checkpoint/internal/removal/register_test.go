package removal

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/faultfixture"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/checkpointtest"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/operationtest"
	wssubmission "github.com/hishamkaram/delegation-layer/internal/workspaces/submission"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/testsupport/operationfiles"
)

// failOneJournalProof fails the first directory proof of one journal while
// armed, then lets every later barrier through.
type failOneJournalProof struct {
	faultfixture.BaseFaultInjector
	journal string
	armed   bool
}

func (f *failOneJournalProof) OnDirBarrier(path string) error {
	if !f.armed || path != f.journal {
		return nil
	}
	f.armed = false
	return errors.New("injected journal proof failure")
}

// A registration that lost the race decided so from the winner's attempt.
// When that read is not proven, the head change is unproven too: the loser
// returns uncertain durability and reconciles nothing, so the closed winner
// gets no receipt. Once the proof succeeds, the lost race reports the winner
// and qualifies its receipt.
func TestCheckpointRemovalUnprovenLostRaceReconcilesNothing(t *testing.T) {
	store := checkpointtest.NewStore(t)
	original := checkpointtest.QualifiedOrdinary(t, store, true)
	winner := checkpointtest.OpenRemoval(t, store, original, strings.Repeat("2", 32), time.Now().Add(time.Hour))
	attempt := checkpointtest.RegisterRemoval(t, original, winner, 0)
	checkpointtest.CloseLifetime(t, store, winner, checkpointtest.Native, func() { checkpointtest.RecordWork(t, winner, nil) })
	loser := checkpointtest.OpenRemoval(t, store, original, strings.Repeat("3", 32), time.Now().Add(time.Hour))
	deps := wssubmission.OperationOptions{Runtime: operationtest.UnavailableRuntime{}}

	fault := &failOneJournalProof{journal: operationfiles.OperationDirectory(store, original.Request().OperationID), armed: true}
	operationtest.SetStoreFault(t, store, fault)
	ack, err := registerOpenedCheckpointRemoval(t.Context(), store, original, loser, deps, 0)
	if !errors.Is(err, prooferr.ErrUncertainDurability) || fault.armed || ack.Authorized() {
		t.Fatalf("unproven lost race = %+v, %v (proof failed: %t); want uncertain durability and no acknowledgement", ack, err, !fault.armed)
	}
	if _, err = original.CheckpointRemovalReceipt(t.Context(), attempt); !task.RecordAbsent(err) {
		t.Fatalf("winner receipt after an unproven lost race = %v; want none", err)
	}

	ack, err = registerOpenedCheckpointRemoval(t.Context(), store, original, loser, deps, 0)
	if err != nil || !ack.Authorized() || ack.OperationID() != attempt.OperationID {
		t.Fatalf("proven lost race = %+v, %v; want the winner acknowledged", ack, err)
	}
	if receipt, receiptErr := original.CheckpointRemovalReceipt(t.Context(), attempt); receiptErr != nil || receipt.Status != checkpointcontract.CheckpointRemoved {
		t.Fatalf("winner receipt after the proven lost race = %+v, %v", receipt, receiptErr)
	}
}
