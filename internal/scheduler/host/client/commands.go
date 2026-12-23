package client

import (
	"context"
	"errors"

	hostcontrol "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/control"
	hostproc "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/process"
	hostreply "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/reply"
	hoststop "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/stop"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"

	hostjournal "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/journal"
	hostwire "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/wire"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
)

// Query consumes an already opened passive reader. Neither Observe nor Stop
// initializes a root, creates directories, migrates or starts infrastructure.
type Query struct {
	Store *taskdir.ReadOnlyStore
	// Operation is set only for an installation coordinator resuming hosts.
	Operation string
}

// Observe only reads pinned records and authenticates the recorded endpoint.
// It never opens or probes H. Absence/refusal is not proof of stopped state.
func Observe(ctx context.Context, query Query) (protocol.Status, error) {
	if ctx == nil || query.Store == nil {
		return protocol.Status{}, errors.New("scheduler host observation requires an existing passive reader and context")
	}
	epoch, present, err := hostjournal.ReadLatest(ctx, query.Store, query.Store.RootID())
	if err != nil {
		return protocol.Status{State: "degraded", LastError: "host_unreachable"}, err
	}
	if !present {
		return protocol.Status{State: "no_host_observed", Protocol: protocol.ProtocolVersion}, nil
	}
	if epoch.Kind == hostjournal.Foreground {
		return observeForeground(ctx, query, epoch)
	}
	response, err := hostcontrol.Exchange[hostwire.HealthResponse](ctx, epoch, "health")
	if err == nil {
		err = hostcontrol.ValidateResponse(response.Status, epoch)
	}
	if err == nil && response.Code != "" && response.Code != "invalid_control" {
		err = hostcontrol.ResponseError(response.Code)
	}
	if err != nil {
		status := protocol.Status{State: "degraded", Epoch: epoch.Epoch, Protocol: epoch.Protocol, BuildID: epoch.BuildID, Host: epoch.Host, LastError: "host_unreachable"}
		if hostreply.Disconnected(err) {
			status.State, status.LastError = "no_host_observed", ""
			return status, nil
		}
		return status, hostreply.Pending(err)
	}
	status, err := response.Status.Value()
	if err != nil {
		return protocol.Status{State: "degraded", LastError: "host_unreachable"}, errors.Join(protocol.ErrIdentity, err)
	}
	health, healthErr := hostwire.DecodeHealth(response)
	return protocol.ApplyInstallationHealth(status, health), healthErr
}

// Stop captures one exact generation and never redirects its request to a
// replacement host. Acceptance follows the owner's durable stopped fence;
// completion additionally observes exact host/child process absence.
func Stop(ctx context.Context, query Query) (protocol.StopResult, error) {
	if ctx == nil || query.Store == nil {
		return protocol.StopResult{}, errors.New("scheduler host stop requires an existing passive reader and context")
	}
	epoch, present, err := hostjournal.ReadLatestForStop(ctx, query.Store, query.Store.RootID())
	if err != nil {
		return protocol.StopResult{}, err
	}
	if !present {
		return protocol.StopResult{Status: protocol.Status{State: "no_host_observed", Protocol: protocol.ProtocolVersion}}, protocol.ErrPending
	}
	if epoch.Kind == hostjournal.Foreground {
		status, observeErr := observeForeground(ctx, query, epoch)
		return protocol.StopResult{Status: status}, errors.Join(protocol.ErrPending, observeErr)
	}
	response, requestErr := hostcontrol.Contact(ctx, epoch, "stop")
	return hoststop.Recover(ctx, query.Store, epoch, response, requestErr)
}

// ObserveRetention reads the currently recorded host's retention report.
func ObserveRetention(ctx context.Context, query Query) (hostretention.Status, error) {
	return observeRetention(ctx, query, nil)
}

// ObserveRetentionAt rejects a new generation between host and retention
// observations, so a status response never combines two hosts' reports.
func ObserveRetentionAt(ctx context.Context, query Query, observed protocol.Status) (hostretention.Status, error) {
	return observeRetention(ctx, query, &observed)
}

func observeRetention(ctx context.Context, query Query, observed *protocol.Status) (hostretention.Status, error) {
	if ctx == nil || query.Store == nil {
		return hostretention.Status{}, errors.New("scheduler host retention observation requires an existing passive reader and context")
	}
	epoch, present, err := hostjournal.ReadLatest(ctx, query.Store, query.Store.RootID())
	if err != nil || !present || epoch.Kind == hostjournal.Foreground {
		return hostretention.Status{}, errors.Join(protocol.ErrPending, err)
	}
	if observed != nil {
		if err = hostcontrol.ValidateResponse(hostwire.EncodeStatus(*observed), epoch); err != nil {
			return hostretention.Status{}, err
		}
	}
	return hostcontrol.RetentionStatus(ctx, epoch)
}

func observeForeground(ctx context.Context, query Query, epoch hostjournal.Epoch) (protocol.Status, error) {
	status := protocol.Status{State: "foreground", Epoch: epoch.Epoch, Protocol: epoch.Protocol, BuildID: epoch.BuildID, Host: epoch.Host, LastError: "foreground_stop_required"}
	present, err := hostproc.Present(epoch.Host)
	if err != nil {
		return status, err
	}
	if !present {
		status.State, status.LastError = "no_host_observed", ""
		return status, nil
	}
	finished, err := hostjournal.ForegroundFinished(ctx, query.Store, epoch)
	if err != nil || !finished {
		return status, err
	}
	status.State, status.LastError = "no_host_observed", ""
	return status, nil
}
