package schedulerhost

import (
	"context"
	"errors"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/app/commandfailure"
	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"

	"github.com/hishamkaram/delegation-layer/internal/pathstate"

	"github.com/hishamkaram/delegation-layer/internal/app/hostview"

	hostclient "github.com/hishamkaram/delegation-layer/internal/scheduler/host/client"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Control(ctx context.Context, a commandinput.Values, registry func() predicate.Registry) (result controlresponse.Envelope, exitCode int, resultErr error) {
	response := controlresponse.New("scheduler")
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	root, err := taskstatepath.ResolveRoot(a.Root)
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, registry())
	if pathstate.OnlyMissing(err) {
		response.Scheduler = &hostview.Response{State: "no_host_observed", NextAction: "start_required"}
		return response, 0, nil
	}
	if err != nil {
		return commandfailure.Result(response, err, 1)
	}
	defer func() {
		result, exitCode, resultErr = commandfailure.AfterClose(result, exitCode, resultErr, reader.Close())
	}()
	response.RootID = reader.RootID()
	query := hostclient.Query{Store: reader}
	if a.SchedulerAction == "stop" {
		stopped, stopErr := hostclient.Stop(ctx, query)
		observed := Project(stopped.Status)
		if stopped.Accepted || observed.State == "no_host_observed" || observed.State == "foreground" {
			observed.StopAccepted = &stopped.Accepted
		}
		if observed.State == "foreground" {
			observed.NextAction = "stop_foreground_runtime"
		}
		response.Scheduler = &observed
		code := ResultCode(stopErr)
		if code == 3 {
			response.Pending = &controlresponse.Pending{Kind: "scheduler"}
			return response, code, nil
		}
		return commandfailure.Result(response, stopErr, code)
	}
	observed, err := hostclient.Observe(ctx, query)
	projection := Project(observed)
	if err == nil && observed.Epoch != "" && observed.State != "no_host_observed" && observed.State != "foreground" {
		projection.Retention = observeSchedulerRetention(ctx, query)
	}
	response.Scheduler = &projection
	return commandfailure.Result(response, err, ResultCode(err))
}

// observeSchedulerRetention reads the live host's retention report. Failure
// to read it never changes host status: the report is "unknown", not off.
func observeSchedulerRetention(ctx context.Context, query hostclient.Query) *hostretention.Status {
	retention, err := hostclient.ObserveRetention(ctx, query)
	switch {
	case errors.Is(err, hostretention.ErrInvalid), errors.Is(err, protocol.ErrIncompatible), errors.Is(err, protocol.ErrIdentity):
		return &hostretention.Status{State: hostretention.Unknown, Reason: "retention_report_invalid"}
	case err != nil:
		return &hostretention.Status{State: hostretention.Unknown, Reason: "retention_unobserved"}
	}
	return &retention
}
