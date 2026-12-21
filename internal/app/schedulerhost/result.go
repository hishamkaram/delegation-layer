package schedulerhost

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/protocol"

	"github.com/hishamkaram/delegation-layer/internal/app/hostview"

	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"

	"github.com/hishamkaram/delegation-layer/internal/task"
)

func ResultCode(err error) int {
	if err == nil {
		return 0
	}
	if errors.Is(err, protocol.ErrPending) && prooferr.AllErrorCauses(err, func(cause error) bool {
		return errors.Is(cause, protocol.ErrPending) || errors.Is(cause, context.DeadlineExceeded) || errors.Is(cause, task.ErrLockBusy)
	}) {
		return 3
	}
	return 1
}

func Project(observed protocol.Status) hostview.Response {
	result := hostview.Response{
		HostReady: observed.HostReady, Health: observed.Health,
		State: observed.State, Epoch: observed.Epoch, Attempt: observed.Attempt,
		Ready: observed.Ready, Fault: observed.Fault, NextRetryAt: observed.NextRetryAt, LastError: observed.LastError,
	}
	if observed.HostReady && observed.Health != nil && !observed.Fault && !observed.StopAccepted {
		switch observed.Health.State {
		case "degraded":
			result.NextAction = "repair_installation_and_restart"
		case "unsupported":
			result.NextAction = "restart_scheduler"
		case "unknown":
			result.NextAction = "inspect_installation_health"
		}
	}
	return result
}
