package checkpoint

import (
	"errors"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	checkpointcontract "github.com/hishamkaram/delegation-layer/internal/workspace/contract/checkpoint"
	"github.com/hishamkaram/delegation-layer/internal/workspaces/internal/testsupport/operationtest"
)

// Listing checkpoints and describing one from its committed records issue no
// durability barrier.
func TestCheckpointDescriptionIssuesNoBarrier(t *testing.T) {
	store, qualified, pending := checkpointInventory(t)
	probe := &operationtest.BarrierProbe{}
	operationtest.SetStoreFault(t, store, probe)

	page, cursor, err := ListCheckpoints(t.Context(), store, "", 10)
	if err != nil || cursor != "" || len(page) != 2 || page[0].ID != qualified.Request().OperationID || page[1].ID != pending.Request().OperationID {
		t.Fatalf("checkpoint list = %+v, cursor %q, %v; want both creations", page, cursor, err)
	}
	if page[0].State != checkpointcontract.CheckpointCheckpointed || !page[0].Usable || page[1].State != CheckpointPending {
		t.Fatalf("checkpoint list states = %+v", page)
	}
	probe.RequireNone(t, "checkpoint list")

	described, err := DescribeLoadedCheckpoint(t.Context(), qualified)
	if err != nil || described.State != checkpointcontract.CheckpointCheckpointed || !described.Usable {
		t.Fatalf("checkpoint description = %+v, %v", described, err)
	}
	probe.RequireNone(t, "checkpoint description")

	loaded, err := DescribeCheckpoint(t.Context(), store, qualified.Request().OperationID)
	if err != nil || loaded != described {
		t.Fatalf("loaded checkpoint description = %+v, %v; want %+v", loaded, err, described)
	}
	probe.RequireNone(t, "loaded checkpoint description")
}

// An acting read of the same checkpoint journal still proves what it returns.
func TestCheckpointActingReadStillProves(t *testing.T) {
	store, qualified, _ := checkpointInventory(t)
	operationtest.SetStoreFault(t, store, &operationtest.BarrierProbe{})

	receipt, err := qualified.CheckpointReceipt(t.Context())
	if !errors.Is(err, prooferr.ErrUncertainDurability) || !reflect.ValueOf(receipt).IsZero() {
		t.Fatalf("acting receipt read with a failed barrier = %+v, %v; want no receipt and uncertain durability", receipt, err)
	}
	store.SetFaultInjector(nil)
	receipt, err = qualified.CheckpointReceipt(t.Context())
	if err != nil || receipt.Status != checkpointcontract.CheckpointCheckpointed {
		t.Fatalf("acting receipt read after the barrier recovered = %+v, %v", receipt, err)
	}
}
