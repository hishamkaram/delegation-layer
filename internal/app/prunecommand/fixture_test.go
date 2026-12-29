package prunecommand

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"
	prunetest "github.com/hishamkaram/delegation-layer/internal/app/prunecommand/testsupport"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/pueue"

	taskprune "github.com/hishamkaram/delegation-layer/internal/app/prune"

	"github.com/hishamkaram/delegation-layer/internal/app/prunefacts"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

type pruneFixture struct{ *prunetest.State }

func newPruneFixture(t *testing.T) *pruneFixture {
	t.Helper()
	return &pruneFixture{State: prunetest.New(t)}
}

// fixtureBatchDuration never ends a batch, so batchTasks alone decides where
// batches split. With the product's duration, a slow host splits them earlier
// and changes which batch a test's injected fault reaches.
const fixtureBatchDuration = time.Hour

func (f *pruneFixture) environment(observed *atomic.Int32) Environment {
	return Environment{
		now:       func() time.Time { return f.Clock },
		bootstrap: pueue.WithExistingBootstrapLockContext,
		observeQueue: func(context.Context, *taskdir.Store) (prunefacts.Queue, error) {
			if observed != nil {
				observed.Add(1)
			}
			return prunefacts.QueueFromJobs(f.Store.RootID, f.Jobs), nil
		},
		transitionPending: privatePruneTransitionPending,
		batchTasks:        pruneBatchTasks,
		batchDuration:     fixtureBatchDuration,
	}
}

// A pruneObservation captures all three outputs for assertions and retries.
type pruneObservation struct {
	response controlresponse.Envelope
	code     int
	err      error
}

func observedPrune(response controlresponse.Envelope, code int, err error) pruneObservation {
	return pruneObservation{response: response, code: code, err: err}
}

func fixtureRegistry() predicate.Registry { return nativecatalog.New().Registry() }

func allowApply(ctx context.Context) error { return ctx.Err() }

func unexpectedCheckpoint(t *testing.T) func(context.Context) error {
	t.Helper()
	return func(context.Context) error {
		t.Fatal("preflight refusal invoked the scheduler checkpoint")
		return nil
	}
}

func (f *pruneFixture) prune(t *testing.T, ctx context.Context, apply bool, env Environment) pruneObservation {
	t.Helper()
	return observedPrune(env.Run(ctx, f.Root, time.Hour, apply, fixtureRegistry))
}

func requirePruneReport(t *testing.T, result pruneObservation, code int) *taskprune.Response {
	t.Helper()
	report := result.response.TaskPrune
	if result.code != code || report == nil {
		t.Fatalf("prune code=%d want %d err=%v report=%+v", result.code, code, result.err, report)
	}
	return report
}
