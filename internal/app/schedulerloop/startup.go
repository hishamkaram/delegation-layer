package schedulerloop

import (
	"context"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/task/lockcontention"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"

	"github.com/hishamkaram/delegation-layer/internal/pathstate"

	"github.com/hishamkaram/delegation-layer/internal/app/schedulereadiness"

	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host"
	runfailure "github.com/hishamkaram/delegation-layer/internal/scheduler/runtime/failure"
	schedulestorage "github.com/hishamkaram/delegation-layer/internal/scheduler/storage"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
)

type Startup struct {
	Resident        bool
	ReadFD, WriteFD int
	Ownership       func() string
	Open            func(context.Context, string, bool) (*taskdir.Store, error)
	Loop            func(context.Context, string, string, contract.Store) error
}

// Run owns the root/store/lease through the loop's joined shutdown.
// Startup opens existing storage only; schedule create owns initialization.
func (startup Startup) Run(ctx context.Context, requestedRoot string) (result controlresponse.Envelope, exitCode int, resultErr error) {
	response := controlresponse.New("scheduler")
	if ctx == nil {
		return commandfailure.Result(response, errors.New("scheduler requires a context"), 2)
	}
	if startup.Ownership() != metarecord.RunnerOwnershipManaged {
		return commandfailure.Result(response, errors.New("scheduler run requires Delegate's managed worker; omit --runner and invoke the matching colocated delegate/delegate-run build"), 2)
	}
	root, err := taskstatepath.ResolveRoot(requestedRoot)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	store, err := startup.Open(ctx, root, false)
	if err != nil {
		return commandfailure.Result(response, schedulerStorageError(err), 1)
	}
	defer func() {
		result, exitCode, resultErr = commandfailure.AfterClose(result, exitCode, resultErr, store.Close())
	}()
	response.RootID = store.RootID
	schedules, err := schedulestorage.Open(ctx, store)
	if err != nil {
		return commandfailure.Result(response, schedulerStorageError(err), 1)
	}
	var lease *scheduler.OwnerLease
	var hostLease *host.Lease
	var foreground *host.Foreground
	defer func() {
		closeErr := closeSchedulerRuntimeOwners(context.WithoutCancel(ctx), schedules, lease, hostLease, foreground)
		result, exitCode, resultErr = commandfailure.AfterClose(result, exitCode, resultErr, closeErr)
	}()
	if !startup.Resident {
		hostLease, err = host.AcquireHostLease(ctx, store)
		if err != nil {
			return commandfailure.Result(response, err, 1)
		}
		foreground, err = hostLease.AnnounceForeground(ctx, store)
		if err != nil {
			return commandfailure.Result(response, err, 1)
		}
	}
	lease, err = scheduler.AcquireOwnerLease(ctx, store)
	if err != nil {
		if startup.Resident && lockcontention.Only(err) {
			return commandfailure.Result(response, err, host.ChildBusyExitCode)
		}
		return commandfailure.Result(response, schedulerStorageError(err), 1)
	}
	run := func(runCtx context.Context) error {
		return startup.Loop(runCtx, root, store.RootID, schedules)
	}
	if startup.Resident {
		err = host.RunChild(ctx, host.ChildConfig{
			RootID: store.RootID,
			ReadFD: startup.ReadFD, WriteFD: startup.WriteFD,
			BeforeReady: func(checkCtx context.Context) error { return schedulereadiness.CheckDefinitions(checkCtx, schedules) },
		}, run)
	} else {
		err = run(ctx)
	}
	return commandfailure.Result(response, err, schedulerResultCode(err))
}

func closeSchedulerRuntimeOwners(ctx context.Context, schedules contract.Store, execution *scheduler.OwnerLease, controller *host.Lease, foreground *host.Foreground) error {
	resultErr := schedules.Close()
	if execution != nil {
		closeErr := execution.Close()
		resultErr = errors.Join(resultErr, closeErr)
		if closeErr == nil && foreground != nil {
			resultErr = errors.Join(resultErr, foreground.Finish(ctx))
		}
	}
	if foreground != nil {
		resultErr = errors.Join(resultErr, foreground.Close())
	}
	if controller != nil {
		resultErr = errors.Join(resultErr, controller.Close())
	}
	return resultErr
}

func schedulerRuntimeError(err error, resident bool) error {
	if resident && errors.Is(err, runfailure.ErrTaskCleanupUnresolved) {
		return fmt.Errorf("%w: scheduler task cleanup remains unresolved: %w", protocol.ErrCleanupUnresolved, err)
	}
	if resident && (prooferr.DecisionIs(err, taskfault.ErrUnsupportedSchema) || prooferr.DecisionIs(err, contract.ErrMigrationRequired) || prooferr.DecisionIs(err, task.ErrInvariantFault)) {
		return fmt.Errorf("%w: scheduler storage validation failed: %w", protocol.ErrIncompatible, err)
	}
	return err
}

func schedulerStorageError(err error) error {
	if pathstate.OnlyMissing(err) {
		return fmt.Errorf("scheduler storage is absent; create a schedule first: %w", err)
	}
	return err
}

func schedulerResultCode(err error) int {
	if err != nil {
		return 1
	}
	return 0
}
