package host

import (
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/reply"
	"github.com/hishamkaram/delegation-layer/internal/scheduler/host/internal/wire"
)

// Only the H owner changes pause state. The ordinary event loop continues to
// handle status and explicit stop while joining the child's Wait and retention.
// A pause acknowledges intent. Readiness for replacement is observed separately.
func (s *service) handover(request controlRequest) (bool, error) {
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
	s.pausing = true
	s.retention.StopScheduling()
	if err := s.child.control.stopSending(); err != nil {
		s.degrade("child_channel_close_failed")
		return s.status.LastError
	}
	return ""
}

func (s *service) upgradeReady() bool {
	u := s.config.Upgrade
	return u != nil && u.Pending != nil && u.Restart != nil && !s.permanent && !s.status.StopAccepted && (s.pausing || s.snapshot().HostReady)
}
