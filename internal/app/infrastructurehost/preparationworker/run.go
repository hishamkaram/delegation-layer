package preparationworker

import (
	"context"
	"errors"
	"os"

	queueprotocol "github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	infradisposition "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/disposition"
	infralaunch "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/launch"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrapreparation "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/preparation"
	infraretained "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/retained"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

type Result struct {
	Disposition infradisposition.Disposition
	Report      infrapreparation.ManualMigrationReport
	Err         error
}

// This per-operation worker owns the entire canonical action, including its
// internal partial clients. Result is immutable after Done. Callback expiry
// ends observation only; the fixed resident joins cleanup before disposing of
// its own guards. Options and canonical client-close behavior are unchanged.
type workerState struct {
	done   chan struct{}
	result Result
}

func Run(ctx context.Context, selected infralaunch.LaunchContext, prepare func(infralaunch.LaunchContext) Result) Result {
	if ctx == nil || prepare == nil {
		return Result{Err: os.ErrInvalid}
	}
	if err := ctx.Err(); err != nil {
		return Result{Err: err}
	}
	accepted := selected.Clone()
	worker := &workerState{done: make(chan struct{})}
	go func() {
		result := Result{Err: infraorigin.ErrIdentity}
		defer func() { worker.result = result; close(worker.done) }()
		result = prepare(accepted)
	}()
	select {
	case <-worker.done:
		return worker.result
	case <-ctx.Done():
		// Prefer an already completed action over an expired observation.
		select {
		case <-worker.done:
			return worker.result
		default:
			var retained infraretained.ResidentCleanupCompletion = &RetainedError{worker: worker, cause: errors.Join(queueprotocol.ErrInFlight, ctx.Err())}
			return Result{Err: retained}
		}
	}
}

type RetainedError struct {
	worker *workerState
	cause  error
}

func (e *RetainedError) Error() string {
	return "resident preparation completion retained: " + e.cause.Error()
}

func (e *RetainedError) Unwrap() error         { return e.cause }
func (*RetainedError) RetainsResidentCleanup() {}
func (e *RetainedError) CleanupDone() <-chan struct{} {
	return e.worker.done
}

func (e *RetainedError) CleanupErr() error {
	select {
	case <-e.worker.done:
		return e.worker.result.Err
	default:
		return queueprotocol.ErrInFlight
	}
}

func (e *RetainedError) CleanupPending() bool {
	select {
	case <-e.worker.done:
		return retains(e.worker.result.Err)
	default:
		return true
	}
}

func retains(cause error) bool {
	return prooferr.AnyErrorNode(cause, func(node error) bool {
		if _, retained := node.(interface{ RetainsResidentCleanup() }); !retained {
			return false
		}
		if owner, tracked := node.(interface{ CleanupPending() bool }); tracked {
			return owner.CleanupPending()
		}
		return true
	})
}
