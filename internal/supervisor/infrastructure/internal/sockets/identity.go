package sockets

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/rootidentity"
	infraorigin "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/origin"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"golang.org/x/sys/unix"
)

// SameInode compares identity independently of mode. A mode change prevents
// serving while leaving the original owner's socket eligible for cleanup.
func SameInode(stat unix.Stat_t, endpoint infrastartup.EndpointIdentity) bool {
	return uint64(stat.Dev) == endpoint.SocketDev && uint64(stat.Ino) == endpoint.SocketInode
}

func Match(socket unix.Stat_t, endpoint infrastartup.EndpointIdentity) error {
	if uint32(socket.Mode)&0o7777 != 0o600 || !SameInode(socket, endpoint) {
		return infraorigin.ErrIdentity
	}
	return nil
}

func RequireLive(ctx context.Context, store *taskdir.ReadOnlyStore, pin taskdir.RootPin, endpoint infrastartup.EndpointIdentity) error {
	if err := rootidentity.RequirePin(ctx, store, pin); err != nil {
		return err
	}
	socket, err := Observe(endpoint.Path)
	if err != nil {
		return err
	}
	if err = Match(socket, endpoint); err != nil {
		return err
	}
	return ctx.Err()
}

func RequireClosedOrMatching(ctx context.Context, store rootidentity.Observer, pin taskdir.RootPin, endpoint infrastartup.EndpointIdentity) error {
	if err := rootidentity.RequirePin(ctx, store, pin); err != nil {
		return err
	}
	socket, err := Observe(endpoint.Path)
	if err != nil && !task.RecordAbsent(err) {
		return err
	}
	if err == nil {
		if err = Match(socket, endpoint); err != nil {
			return err
		}
	}
	return rootidentity.RequirePin(ctx, store, pin)
}
