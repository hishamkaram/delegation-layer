package host

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/reply"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/wire"
	hostretention "github.com/hishamkaram/delegation-layer/internal/scheduler/host/retention"
)

// The service starts one transfer under H after both the child and the
// retention worker join. A failed attempt is final for this host epoch.
type retentionTransfer struct {
	done <-chan error
	err  error
}

func (t *retentionTransfer) result() <-chan error {
	if t == nil {
		return nil
	}
	return t.done
}

func (s *service) advancePause(ctx context.Context) {
	if s.pausing && !s.permanent && s.child == nil && s.retention.Results() == nil && s.transfer == nil {
		s.beginTransfer(ctx)
	}
}

func (s *service) beginTransfer(ctx context.Context) {
	done := make(chan error, 1)
	s.transfer = &retentionTransfer{done: done}
	go func() { done <- s.retention.Transfer(context.WithoutCancel(ctx)) }()
}

func (s *service) finishTransfer(err error) {
	s.transfer.done, s.transfer.err = nil, err
	if err != nil {
		s.retention.TransferFailed()
	}
}

// Only the H owner changes pause state. The ordinary event loop continues to
// handle status and explicit stop while joining the child's Wait and retention.
// A pause acknowledges intent. Readiness for replacement is observed separately.
func (s *service) handover(ctx context.Context, request controlRequest) (bool, error) {
	response := wire.Response{}
	update := s.config.Upgrade
	if !s.upgradeReady() {
		response.Code = "incompatible"
	} else {
		switch request.request.Action {
		case "upgrade-check":
			response.Executable = s.config.Executable
			response.PueueConfig = update.PueueConfig
			response.RetentionOlderThan = s.retention.Status().OlderThan
		case "upgrade-pause":
			response.Code = s.pause()
		case wire.ReturnAction:
			response.Code = s.returnToService(ctx, request.request.Operation)
		case "upgrade-resume":
			if pending, err := update.Pending(s.config.Store.Root); err != nil || pending || s.snapshot().State != "paused" {
				response.Code = "upgrade_pending"
			}
		}
	}
	response.Accepted = response.Code == ""
	response.Status = wire.EncodeStatus(s.snapshot())
	request.reply <- controlResponse{Response: response}
	if request.request.Action != "upgrade-resume" || !response.Accepted {
		return false, nil
	}
	if err := <-request.served; !reply.LostOnly(err) && err != nil {
		return true, err
	}
	// The CLI may re-enter only after a clean Serve return, including the H
	// and E barriers, control endpoint shutdown and all store closes.
	update.Restart(s.retention.Status().OlderThan)
	return true, nil
}

func (s *service) pause() string {
	if pending, err := s.config.Upgrade.Pending(s.config.Store.Root); err != nil || !pending {
		return "upgrade_not_pending"
	}
	if s.pausing {
		return ""
	}
	if s.transfer != nil {
		return hostretention.PolicyWriteUnconfirmed
	}
	s.pausing = true
	s.retention.StopScheduling()
	if err := s.child.control.stopSending(); err != nil {
		s.degrade("child_channel_close_failed")
		return s.status.LastError
	}
	return ""
}

// A failed transfer cannot authorize installing a replacement. Only the
// active rollback of this exact participant can restart the original child.
func (s *service) returnToService(ctx context.Context, operation string) string {
	update := s.config.Upgrade
	if !s.pausing || s.transfer == nil || s.transfer.err == nil || update.Returning == nil || operation == "" {
		return "identity"
	}
	if pending, err := update.Pending(s.config.Store.Root); err != nil || pending {
		return "upgrade_pending"
	}
	if err := update.Returning(operation, s.epoch.Epoch, s.retention.Status()); err != nil {
		return "identity"
	}
	if ctx.Err() != nil {
		return "upgrade_pending"
	}
	s.pausing = false
	s.status.State, s.status.LastError = "starting", ""
	s.launch(ctx)
	return ""
}

func (s *service) upgradeReady() bool {
	u := s.config.Upgrade
	return u != nil && u.Pending != nil && u.Restart != nil && !s.permanent && !s.status.StopAccepted && (s.pausing || s.snapshot().HostReady)
}
