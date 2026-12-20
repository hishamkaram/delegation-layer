package recordfixture

import (
	"context"
	"os"
	"slices"

	lifetimerecord "github.com/hishamkaram/delegation-layer/internal/task/lifetime"
	lifetimeclosure "github.com/hishamkaram/delegation-layer/internal/task/lifetime/closure"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/lifetimeread"
)

func (r *Journal) ReadLifetimeWorkerWaitContext(ctx context.Context) (*lifetimerecord.LifetimeWorkerWaitRecord, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.script.ExistingCompletion == nil {
		return nil, os.ErrNotExist
	}
	record := *r.script.ExistingCompletion
	return &record, nil
}

func (r *Journal) ReadLifetimeWorkerContext(ctx context.Context) (*lifetimerecord.LifetimeWorkerRecord, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.script.ExistingWorker == nil {
		return nil, os.ErrNotExist
	}
	record := *r.script.ExistingWorker
	return &record, nil
}

func (r *Journal) ReadLifetimeLaunchesContext(ctx context.Context) ([]lifetimerecord.LifetimeLaunchRecord, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.existingLaunches), nil
}

func (r *Journal) ReadLifetimeUnlaunchedContext(ctx context.Context) (*lifetimerecord.LifetimeUnlaunchedRecord, error) {
	if ctx == nil {
		return nil, context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.script.UnlaunchedReadErr != nil {
		return nil, r.script.UnlaunchedReadErr
	}
	return nil, os.ErrNotExist
}

// LoadDurableLifetimeEvidenceContext reads through the fake's own readers,
// then applies the injected barrier result the way a store's proof would.
func (r *Journal) LoadDurableLifetimeEvidenceContext(ctx context.Context, accept lifetimeread.LifetimeEvidenceAccept) (taskdir.Durable[lifetimeclosure.LifetimeEvidence], error) {
	return Prove(ctx, r, accept, func() error {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.acknowledgements++
		return r.script.AcknowledgeErr
	})
}

func (r *Journal) TaskLaunchRefusedContext(ctx context.Context) (bool, error) {
	if ctx == nil {
		return false, context.Canceled
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.script.LaunchRefused, ctx.Err()
}
