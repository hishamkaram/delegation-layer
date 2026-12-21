package stop

import (
	"context"
	"errors"

	hostproc "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/process"
	hostreply "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/reply"

	hostjournal "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/journal"
	hostwire "github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/wire"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

func Recover(ctx context.Context, reader hostjournal.StopReader, epoch hostjournal.Epoch, response hostwire.Response, requestErr error) (protocol.StopResult, error) {
	observed := protocol.StopResult{Status: protocol.Status{State: "degraded", Epoch: epoch.Epoch, Protocol: epoch.Protocol, BuildID: epoch.BuildID, Host: epoch.Host, LastError: "host_unreachable"}}
	if response.Status.Epoch != "" {
		status, err := response.Status.Value()
		if err != nil {
			requestErr = errors.Join(requestErr, protocol.ErrIdentity, err)
		} else {
			observed.Status = status
			observed.Accepted = response.Accepted
		}
	}
	recovered, fenceErr := hostjournal.AwaitStoppedFence(ctx, reader, epoch)
	if task.RecordAbsent(fenceErr) {
		if hostreply.Disconnected(requestErr) {
			observed.Status.State, observed.Status.LastError, observed.Status.HostReady = "no_host_observed", "", false
		}
		return observed, hostreply.Pending(requestErr)
	}
	if fenceErr != nil {
		if !recovered.Accepted {
			recovered = observed
		}
		return recovered, errors.Join(hostreply.Pending(requestErr), fenceErr)
	}
	// An exact durable fence replaces only transport uncertainty. Authentication,
	// protocol and storage faults remain visible alongside recovered acceptance.
	if requestErr == nil || hostreply.LostOnly(requestErr) || hostreply.Disconnected(requestErr) {
		requestErr = nil
	}
	return finishStop(ctx, recovered, requestErr)
}

func finishStop(ctx context.Context, result protocol.StopResult, requestErr error) (protocol.StopResult, error) {
	if err := hostproc.WaitAbsent(ctx, result.Status.Host); err != nil {
		return result, errors.Join(protocol.ErrPending, requestErr, err)
	}
	if result.Status.Child != nil {
		if err := hostproc.WaitAbsent(ctx, *result.Status.Child); err != nil {
			return result, errors.Join(protocol.ErrPending, requestErr, err)
		}
	}
	result.Stopped, result.Status.Ready, result.Status.HostReady, result.Status.State = true, false, false, "stopped"
	return result, requestErr
}
