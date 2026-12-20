package taskdir

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/prooffixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/storefixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/submitfixture"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/internal/taskfixture"
)

// A caller that admits the task on its supervisor receipt proves the receipt
// durable; status reads the same receipt without a barrier.
func TestAdmittingReceiptReadProvesTheReceipt(t *testing.T) {
	s := storefixture.Open(t, InitStore)
	td := taskfixture.Supervised(t, s.RootID, s.CreateTask)
	submitfixture.Submit[*SubmissionPermit](t, td)
	want := submitfixture.Receipt(t, td)

	s.SetFaultInjector(prooffixture.FailWinner("supervisor.ref.json"))
	t.Cleanup(func() { s.SetFaultInjector(nil) })
	if observed, err := td.ReadSupervisorReceipt(); err != nil || *observed != want {
		t.Fatalf("status receipt read = %+v, %v; want the visible receipt", observed, err)
	}
	if receipt, err := td.ReadDurableSupervisorReceipt(); receipt != nil || !errors.Is(err, prooferr.ErrUncertainDurability) {
		t.Fatalf("admitting read of an unproven receipt = %+v, %v; want uncertain durability", receipt, err)
	}
	s.SetFaultInjector(nil)
	if receipt, err := td.ReadDurableSupervisorReceipt(); err != nil || *receipt != want {
		t.Fatalf("admitting read of a durable receipt = %+v, %v; want the receipt", receipt, err)
	}
}
