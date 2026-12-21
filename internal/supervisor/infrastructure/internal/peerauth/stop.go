package peerauth

import (
	"context"
	"net"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/localpeer"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/stoprecord"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
)

func StopPeer(ctx context.Context, connection *net.UnixConn, selected stoprecord.Locator) (resultErr error) {
	defer redactOwnerAuthenticationError(&resultErr)
	if err := RequireBoot(ctx, selected.BootID); err != nil {
		return err
	}
	peer, err := localpeer.Read(connection)
	if err != nil {
		return err
	}
	if peer.UID != os.Geteuid() || peer.UID != selected.Assumption.UID || peer.PID != selected.Assumption.Process.PID {
		return infraorigin.ErrIdentity
	}
	return requireOwnerProcessPresent(ctx, selected.Assumption.Process)
}
