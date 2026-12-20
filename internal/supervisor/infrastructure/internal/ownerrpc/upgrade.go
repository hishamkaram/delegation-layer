package ownerrpc

import (
	"bufio"
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contactio"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/exchange"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerwire"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/peerauth"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/sockets"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infraupgrade "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/upgrade"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Upgrade(ctx context.Context, store *taskdir.ReadOnlyStore, pin taskdir.RootPin, request ownerframe.OwnerUpgradeRequest, phase infraupgrade.UpgradeClientPhase) (reply ownerframe.OwnerUpgradeReply, resultErr error) {
	step := infraupgrade.UpgradeClientRecords
	attempted, verified := false, false
	defer func() {
		resultErr = infraupgrade.WrapUpgradeClientFailure(phase, step, attempted && !verified, resultErr)
	}()
	if err := request.Validate(); err != nil {
		return reply, err
	}
	operation, cancel, err := contactio.Context(ctx, request.AuthenticationRequest())
	if err != nil {
		return reply, err
	}
	defer cancel()
	intent, assumption, publication, err := Records(operation, store, pin, request.AuthenticationRequest())
	if err != nil {
		return reply, err
	}
	step = infraupgrade.UpgradeClientIdentity
	if err = peerauth.Client(request.Client); err != nil {
		return reply, err
	}
	step = infraupgrade.UpgradeClientDial
	connection, err := contactio.Dial(operation, publication.Endpoint.Path)
	if err != nil {
		return reply, err
	}
	finish := contactio.WatchCancellation(operation, connection)
	defer func() {
		cleanupErr := errors.Join(finish(), connection.Close())
		if resultErr != nil {
			resultErr = errors.Join(resultErr, contactio.ContextError(operation))
		}
		reply, resultErr = exchange.CompleteUpgrade(reply, phase, step, attempted, verified, resultErr, cleanupErr)
	}()
	step = infraupgrade.UpgradeClientPeerAuthentication
	if err = peerauth.Peer(operation, connection, intent, assumption, publication); err != nil {
		return reply, err
	}
	step = infraupgrade.UpgradeClientEndpointValidation
	if err = sockets.RequireLive(operation, store, pin, publication.Endpoint); err != nil {
		return reply, err
	}
	step = infraupgrade.UpgradeClientRequestWrite
	wrote, err := WriteUpgrade(connection, request)
	attempted = phase == infraupgrade.UpgradeClientMutation && wrote
	if err != nil {
		return reply, err
	}
	step = infraupgrade.UpgradeClientReplyRead
	reply, step, err = readUpgradeContactReply(bufio.NewReader(connection), request)
	if err != nil {
		return ownerframe.OwnerUpgradeReply{}, err
	}
	step = infraupgrade.UpgradeClientRecords
	if _, _, _, err = Records(operation, store, pin, request.AuthenticationRequest()); err != nil {
		return ownerframe.OwnerUpgradeReply{}, err
	}
	verified = true
	return reply, nil
}

func readUpgradeContactReply(reader *bufio.Reader, request ownerframe.OwnerUpgradeRequest) (ownerframe.OwnerUpgradeReply, infraupgrade.UpgradeClientStep, error) {
	data, err := ownerwire.Read(reader, infraorigin.ErrIdentity)
	if err != nil {
		return ownerframe.OwnerUpgradeReply{}, infraupgrade.UpgradeClientReplyRead, err
	}
	reply, err := ownerframe.DecodeOwnerFrame[ownerframe.OwnerUpgradeReply](data)
	if err != nil {
		return ownerframe.OwnerUpgradeReply{}, infraupgrade.UpgradeClientReplyValidation, err
	}
	if reply.Subject() != request {
		return ownerframe.OwnerUpgradeReply{}, infraupgrade.UpgradeClientReplyValidation, infraorigin.ErrIdentity
	}
	return reply, infraupgrade.UpgradeClientReplyValidation, nil
}
