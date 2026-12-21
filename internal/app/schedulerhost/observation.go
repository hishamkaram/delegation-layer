package schedulerhost

import (
	"context"
	"errors"
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/pathstate"

	"github.com/hishamkaram/delegation-layer/internal/app/hostview"

	schedulecommand "github.com/hishamkaram/delegation-layer/internal/scheduler/command"
	hostclient "github.com/hishamkaram/delegation-layer/internal/scheduler/host/client"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// inspectScheduleHost opens only existing metadata and the authenticated host
// endpoint. It never probes H or initializes scheduler/supervisor resources.
func inspectScheduleHost(ctx context.Context, requestedRoot string, registry func() predicate.Registry) (observed hostview.Response, err error) {
	observed.State = "no_host_observed"
	root, err := taskstatepath.ResolveRoot(requestedRoot)
	if err != nil {
		return observed, err
	}
	self, err := executable()
	if err != nil {
		return observed, err
	}
	observed.ServeCommand = []string{self, "--root", root, "scheduler", "serve"}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, registry())
	if pathstate.OnlyMissing(err) {
		return observed, nil
	}
	if err != nil {
		return observed, err
	}
	defer func() { err = errors.Join(err, reader.Close()) }()
	status, err := hostclient.Observe(ctx, hostclient.Query{Store: reader})
	command := observed.ServeCommand
	observed = Project(status)
	observed.ServeCommand = command
	if err != nil {
		return observed, err
	}
	if status.State != "no_host_observed" && status.State != "stopped" {
		err = protocol.CheckCompatible(status)
	}
	return observed, err
}

func Check(root string, registry func() predicate.Registry) error {
	ctx, cancel := context.WithTimeout(context.Background(), schedulecommand.OperationTimeout)
	defer cancel()
	_, err := inspectScheduleHost(ctx, root, registry)
	return err
}

func Finish(root string, registry func() predicate.Registry, result controlresponse.Envelope, code int, prior error) (controlresponse.Envelope, int, error) {
	if code != 0 || prior != nil || result.Schedule == nil {
		return result, code, prior
	}
	ctx, cancel := context.WithTimeout(context.Background(), schedulecommand.OperationTimeout)
	defer cancel()
	observed, err := inspectScheduleHost(ctx, root, registry)
	return savedResult(result, code, prior, observed, err)
}

// savedResult projects host readiness only after a successful
// definition mutation. It never creates a host or changes the saved definition.
func savedResult(result controlresponse.Envelope, code int, prior error, observed hostview.Response, observationErr error) (controlresponse.Envelope, int, error) {
	if prior != nil || code != 0 || result.Schedule == nil {
		return result, code, prior
	}
	result.Schedule.Saved = true
	result.Scheduler = &observed
	if observationErr != nil {
		if observedCode := ResultCode(observationErr); observedCode != 3 {
			return commandfailure.Result(result, observationErr, observedCode)
		}
		code = 3
		if result.Scheduler.NextAction == "" {
			result.Scheduler.NextAction = "inspect_scheduler"
		}
		result.Pending = &controlresponse.Pending{Kind: "scheduler"}
		return result, code, prior
	}
	if observed.Fault {
		return commandfailure.Result(result, fmt.Errorf("scheduler host fault: %s", observed.LastError), 1)
	}
	if observed.State == "ready" && observed.Ready {
		return result, code, prior
	}
	code = 3
	if observed.State == "no_host_observed" || observed.State == "stopped" {
		result.Schedule.NextAction = "start_required"
		result.Scheduler.NextAction = "start_required"
		result.Pending = &controlresponse.Pending{Kind: "start_required"}
		return result, code, prior
	}
	if result.Scheduler.NextAction == "" {
		result.Scheduler.NextAction = "inspect_scheduler"
	}
	result.Pending = &controlresponse.Pending{Kind: "scheduler"}
	return result, code, prior
}
