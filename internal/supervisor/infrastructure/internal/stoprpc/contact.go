package stoprpc

import (
	"bufio"
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/contactio"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/exchange"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/peerauth"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/sockets"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/stoprecord"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

func Contact(ctx context.Context, reader *taskdir.ReadOnlyStore, selected stoprecord.Locator, request ownerframe.OwnerStopRequest) (reply ownerframe.OwnerStopReply, resultErr error) {
	verified := false
	defer func() {
		if resultErr != nil {
			resultErr = exchange.Redact(errors.Join(resultErr, contactio.ContextError(ctx)))
			if !verified {
				reply = ownerframe.OwnerStopReply{}
			}
		}
	}()
	if err := revalidateOwnerStopEndpoint(ctx, reader, selected); err != nil {
		return reply, err
	}
	connection, err := contactio.Dial(ctx, selected.Publication.Endpoint.Path)
	if err != nil {
		return reply, err
	}
	finish := contactio.WatchCancellation(ctx, connection)
	defer func() { resultErr = errors.Join(resultErr, finish(), connection.Close()) }()
	if err = peerauth.StopPeer(ctx, connection, selected); err != nil {
		return reply, err
	}
	if err = revalidateOwnerStopEndpoint(ctx, reader, selected); err != nil {
		return reply, err
	}
	if err = ownerframe.WriteOwnerFrame(connection, request); err != nil {
		return reply, err
	}
	reply, err = ownerframe.ReadOwnerFrame[ownerframe.OwnerStopReply](bufio.NewReader(connection))
	if err != nil {
		return reply, err
	}
	if reply.RootID != request.RootID || reply.Owner != request.Owner || reply.PublicationSHA256 != request.PublicationSHA256 {
		return reply, infraorigin.ErrIdentity
	}
	if _, err = ReobserveSelected(ctx, reader, selected); err != nil {
		return reply, err
	}
	if err = sockets.RequireClosedOrMatching(ctx, reader, selected.Pin, selected.Publication.Endpoint); err != nil {
		return reply, err
	}
	verified = true
	return reply, nil
}

func revalidateOwnerStopEndpoint(ctx context.Context, reader *taskdir.ReadOnlyStore, selected stoprecord.Locator) error {
	if _, err := ReobserveLatest(ctx, reader, selected); err != nil {
		return err
	}
	return sockets.RequireLive(ctx, reader, selected.Pin, selected.Publication.Endpoint)
}
