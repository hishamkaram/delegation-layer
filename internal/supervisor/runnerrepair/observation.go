package runnerrepair

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/pueue"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/runnerrepair/internal/receipts"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/scanread"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ObserveReceipt reports the selected runner's exact published repair.
// Only the mutating repair path can skip work on a proven receipt.
func ObserveReceipt(ctx context.Context, store *taskdir.Store, client *pueue.Client, target RunnerRepairTarget) (bool, error) {
	receipt, name, err := newRunnerRepairReceipt(store, client, target)
	if err != nil {
		return false, err
	}
	// Selecting the supervisor to observe is a report, so the receipt is not proven.
	return receipts.Current(ctx, store, name, receipt, scanread.Observe.ControlReading())
}
