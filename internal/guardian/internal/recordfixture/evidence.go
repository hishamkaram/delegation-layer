package recordfixture

import (
	"context"
	"errors"

	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

// fakeDurableLifetimeEvidence follows the store's rule for a fake: read once,
// let accept refuse, and spend the barrier only on accepted existing records.
func Prove(ctx context.Context, reader lifetimeread.Reader, accept lifetimeread.LifetimeEvidenceAccept, barrier func() error) (taskdir.Durable[lifetimeclosure.LifetimeEvidence], error) {
	evidence, err := lifetimeread.LoadRecords(ctx, reader)
	if err == nil {
		err = accept(evidence)
	}
	if err != nil {
		return taskdir.Durable[lifetimeclosure.LifetimeEvidence]{}, err
	}
	empty := evidence.Intent == nil && evidence.Registration == nil && evidence.Worker == nil &&
		evidence.WorkerWait == nil && evidence.Termination == nil && len(evidence.Launches) == 0
	if !empty {
		if err = errors.Join(barrier(), ctx.Err()); err != nil {
			return taskdir.Durable[lifetimeclosure.LifetimeEvidence]{}, err
		}
	}
	return taskdir.DurableForTest(evidence), nil
}

// unprovenEvidence is the answer of a record store that reports success
// without having proven anything: a zero Durable and no error.
func Unproven(context.Context, lifetimeread.LifetimeEvidenceAccept) (taskdir.Durable[lifetimeclosure.LifetimeEvidence], error) {
	return taskdir.Durable[lifetimeclosure.LifetimeEvidence]{}, nil
}
