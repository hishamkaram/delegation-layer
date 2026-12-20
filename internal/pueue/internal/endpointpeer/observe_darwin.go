//go:build darwin

package endpointpeer

import (
	"context"
	"fmt"
	"net"

	"github.com/hishamkaram/delegation-layer/internal/localpeer"
	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
)

// Observe owns only a short-lived connection. localpeer owns
// native credential reads; the caller binds those facts to a process incarnation.
func Observe(ctx context.Context, path string) (Peer, error) {
	if ctx == nil {
		return Peer{}, context.Canceled
	}
	connection, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		return Peer{}, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("connect private supervisor endpoint: %w", err))
	}
	peer, peerErr := unixConnectionPeer(connection)
	if closeErr := connection.Close(); closeErr != nil {
		return Peer{}, prooferr.JoinOutcome(peerErr, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("close private supervisor endpoint: %w", closeErr)))
	}
	return peer, peerErr
}

func unixConnectionPeer(connection net.Conn) (Peer, error) {
	unixConnection, ok := connection.(*net.UnixConn)
	if !ok {
		return Peer{}, fmt.Errorf("%w: private supervisor endpoint is not a Unix connection", protocol.ErrBinding)
	}
	credentials, err := localpeer.Read(unixConnection)
	if err != nil {
		return Peer{}, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("read private supervisor endpoint peer: %w", err))
	}
	return Peer{PID: credentials.PID, UID: credentials.UID}, nil
}
