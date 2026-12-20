package operatorview

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/task"
	taskdisposition "github.com/hishamkaram/delegation-layer/internal/task/disposition"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/taskfacts"
)

// SettlementReader cannot publish a disposition or acquire a lifetime lease.
type SettlementReader interface {
	lifetimeread.Reader
	ReadOperatorDispositionContext(context.Context) (*taskdisposition.OperatorDispositionRecord, error)
}

// ObserveAdministrativeSettlement stops observation without granting result
// readiness. Existing publication, a collectible seal or canonical native
// closure take precedence, including over a malformed unrelated sidecar.
func ObserveAdministrativeSettlement(ctx context.Context, td SettlementReader, inspection *taskfacts.TaskInspection) (*taskdisposition.OperatorDispositionRecord, error) {
	if inspection != nil && (inspection.Terminal() || inspection.SealExists) {
		return nil, nil
	}
	record, administrativeErr := td.ReadOperatorDispositionContext(ctx)
	if task.RecordAbsent(administrativeErr) {
		return nil, nil
	}
	evidence, err := lifetimeread.LoadEvidence(ctx, td)
	if err != nil {
		return nil, err
	}
	closure, err := lifetimeclosure.ResolveLifetimeClosure(evidence)
	if err != nil || closure.Closed() {
		return nil, err
	}
	return record, administrativeErr
}
