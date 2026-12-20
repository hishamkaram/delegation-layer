package schedulermigration

import (
	"context"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/app/hostview"

	"github.com/hishamkaram/delegation-layer/internal/scheduler"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host"
)

func Run(ctx context.Context, requestedRoot string, open func(context.Context, string, bool) (*taskdir.Store, error)) (result controlresponse.Envelope, exitCode int, resultErr error) {
	response := controlresponse.New("scheduler")
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	root, err := taskstatepath.ResolveRoot(requestedRoot)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	store, err := open(ctx, root, false)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	defer func() {
		result, exitCode, resultErr = commandfailure.AfterClose(result, exitCode, resultErr, store.Close())
	}()
	response.RootID = store.RootID
	// Lock the host first: execution ownership can be momentarily free during
	// managed-host backoff, so the owner lock alone cannot authorize migration.
	controller, err := host.AcquireHostLease(ctx, store)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	defer func() {
		result, exitCode, resultErr = commandfailure.AfterClose(result, exitCode, resultErr, controller.Close())
	}()
	lease, err := scheduler.AcquireOwnerLease(ctx, store)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	defer func() {
		result, exitCode, resultErr = commandfailure.AfterClose(result, exitCode, resultErr, lease.Close())
	}()
	if err = lease.Migrate(ctx); err != nil {
		return commandfailure.Result(response, err, 1)
	}
	response.Scheduler = &hostview.Response{State: "migrated"}
	return response, 0, nil
}
