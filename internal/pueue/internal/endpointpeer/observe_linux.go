//go:build linux

package endpointpeer

import (
	"context"
	"errors"
	"fmt"
	"net"

	"github.com/hishamkaram/delegation-layer/internal/pueue/protocol"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	"golang.org/x/sys/unix"
)

// Observe connects to the exact Unix endpoint and reads the
// SO_PEERCRED credentials of the process that accepted it. It sends no data.
func Observe(ctx context.Context, path string) (Peer, error) {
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
	raw, err := unixConnection.SyscallConn()
	if err != nil {
		return Peer{}, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("access private supervisor endpoint: %w", err))
	}
	var credentials *unix.Ucred
	var credentialErr error
	controlErr := raw.Control(func(descriptor uintptr) {
		credentials, credentialErr = unix.GetsockoptUcred(int(descriptor), unix.SOL_SOCKET, unix.SO_PEERCRED)
	})
	if err = errors.Join(controlErr, credentialErr); err != nil {
		return Peer{}, prooferr.Classify(protocol.ErrBinding, fmt.Errorf("read private supervisor endpoint peer: %w", err))
	}
	if credentials == nil || credentials.Pid <= 0 {
		return Peer{}, fmt.Errorf("%w: private supervisor endpoint peer is unidentified", protocol.ErrBinding)
	}
	return Peer{PID: int(credentials.Pid), UID: int(credentials.Uid)}, nil
}
