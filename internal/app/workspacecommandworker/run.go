package workspacecommandworker

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/workerchild"

	"github.com/hishamkaram/delegation-layer/internal/app/launchorigin"
	"github.com/hishamkaram/delegation-layer/internal/app/runnerargs"

	"github.com/hishamkaram/delegation-layer/internal/app/workspacepublication"
	workspaceoperation "github.com/hishamkaram/delegation-layer/internal/workspace/operation"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	execexpiry "github.com/hishamkaram/delegation-layer/internal/execution/expiry"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"

	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspace "github.com/hishamkaram/delegation-layer/internal/workspace/contract"
	workspaceworker "github.com/hishamkaram/delegation-layer/internal/workspaces/worker"
)

// Run owns the worker's store until the operation and child are closed.
func Run(parsed runnerargs.Values, store *taskdir.Store, environment []string) (resultErr error) {
	defer func() { resultErr = errors.Join(resultErr, store.Close()) }()
	loadContext, cancel := context.WithTimeout(context.Background(), workspace.DefaultBudget)
	operation, err := workspaceoperation.LoadOperation(loadContext, store, parsed.TaskID)
	cancel()
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, operation.Close()) }()
	return runLoaded(parsed, store, operation, environment)
}

func runLoaded(parsed runnerargs.Values, store *taskdir.Store, operation *workspaceoperation.Operation, environment []string) (resultErr error) {
	ctx, cancel := context.WithDeadline(context.Background(), operation.Deadline())
	defer cancel()
	if err := validate(ctx, operation); err != nil {
		return err
	}
	child, err := workerchild.Open(parsed, operation)
	if err != nil {
		return err
	}
	defer func() { resultErr = errors.Join(resultErr, child.Close()) }()
	created, err := operation.Claim(ctx, "start.json")
	if err != nil || !created {
		return errors.Join(task.ErrInvalidPermit, err)
	}
	var candidate workspace.OperationResult
	stopper := &budgetStopper{operation: operation, lifetime: child.Lifetime()}
	workErr, stopErr := execution.RunSupervised(operation.Deadline(), execution.SupervisedOptions{Stopper: stopper, Lifetime: child.Lifetime(), PrepareEnvironment: launchorigin.Prepare(store)}, func(scope execution.PreflightScope) error {
		var actionErr error
		candidate, actionErr = workspaceworker.RunAction(scope, store, operation, environment)
		return actionErr
	})
	if workErr != nil || stopErr != nil {
		failureErr := errors.Join(workErr, stopErr)
		if ctx.Err() == nil {
			return workspacepublication.Failure(ctx, store, operation, failureErr)
		}
		return failureErr
	}
	// The worker publishes only a candidate. The coordinator separately checks
	// this helper's guardian termination and exact child Wait before acceptance.
	return workspacepublication.Result(ctx, store, operation, candidate)
}

func validate(ctx context.Context, operation *workspaceoperation.Operation) error {
	current, err := os.Executable()
	if err != nil {
		return err
	}
	current, err = config.CanonicalizePath(current)
	if err != nil {
		return err
	}
	request := operation.Request()
	if current != request.WorkerExecutable || !time.Now().Before(operation.Deadline()) {
		return taskfault.ErrIdentityMismatch
	}
	_, err = operation.Receipt(ctx)
	return err
}

type budgetStopper struct {
	operation *workspaceoperation.Operation
	lifetime  execution.Lifetime
}

func (s *budgetStopper) PrepareBudget(deadline time.Time) (execexpiry.BudgetRequest, error) {
	if s == nil || s.operation == nil || s.lifetime == nil || !deadline.Equal(s.operation.Deadline()) {
		return nil, task.ErrInvalidPermit
	}
	ctx, cancel := context.WithTimeout(context.Background(), workspace.DefaultBudget)
	defer cancel()
	if _, err := s.operation.Claim(ctx, "stop.json"); err != nil {
		return nil, err
	}
	return func(stopContext context.Context) error {
		return s.lifetime.Terminate(execution.DetachBudgetRequestContext(stopContext))
	}, nil
}
