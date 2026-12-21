package infrastructure

import (
	"context"
	"net"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contactio"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerwire"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/peerauth"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/workslots"
	infraprotocol "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/protocol"
)

func (s *ownerServer) handleStopConnection(parent context.Context, connection *net.UnixConn, request ownerframe.OwnerStopRequest) {
	authentication := request.AuthenticationRequest()
	ctx, cancel, err := contactio.Context(parent, authentication)
	if err != nil {
		s.connectionFault(err)
		return
	}
	defer cancel()
	deadline, _ := ctx.Deadline() // The existing contact boundary requires one.
	if err = s.setRequestDeadline(connection, deadline); err != nil {
		s.connectionFault(err)
		return
	}
	intent, assumption, publication, _, err := s.readResident(ctx)
	if err == nil {
		err = peerauth.Request(ctx, connection, intent, assumption, publication, authentication)
	}
	if err != nil {
		s.connectionFault(err)
		return
	}
	// Reserve a control slot before stopping admission. Pre-auth connections are
	// woken on stop; this authenticated reply must retain its own wire deadline.
	code := ownerframe.OwnerStopBusy
	if err = s.admitConnection(connection, ownerframe.OwnerStatus); err != nil {
		if !workslots.BusyOnly(err) {
			s.connectionFault(err)
			return
		}
		if err = s.setBusyDeadline(connection, ctx); err != nil {
			s.connectionFault(err)
			return
		}
	} else {
		code = s.commitOwnerStop()
	}
	reply := ownerframe.OwnerStopReply{StopProtocol: ownerwire.StopProtocol, RootID: request.RootID, Owner: request.Owner, PublicationSHA256: request.PublicationSHA256, Code: code}
	if err = ownerframe.WriteOwnerFrame(connection, reply); err != nil {
		s.connectionFault(err)
	}
}

// The server owns admission. Its mutex serializes the empty-work decision and
// permanent stop; busy changes no serving state. The runtime retains ownership
// of daemon Wait registration and completion independently of the stop reply.
func (s *ownerServer) commitOwnerStop() ownerframe.OwnerStopCode {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cleanupFailure != nil {
		return ownerframe.OwnerStopFault
	}
	if s.closing || !s.result.Completed() || s.connectionCount(workslots.Operation) != 0 {
		return ownerframe.OwnerStopBusy
	}
	if s.restarts.Active() && s.waits.hasActiveWait() {
		return ownerframe.OwnerStopBusy
	}
	if s.result.PendingDelivery() {
		deadline, err := infraprotocol.CanonicalStartupTime(s.entry.operation.Intent().Deadline)
		if err != nil {
			return ownerframe.OwnerStopFault
		}
		if time.Now().Before(deadline) {
			return ownerframe.OwnerStopBusy
		}
	}
	s.stopAcceptingHeld()
	return ownerframe.OwnerStopAccepted
}
