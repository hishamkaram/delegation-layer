package client

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerrpc"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ProbeOwner authenticates the current resident through its canonical records
// and native socket peer. The caller retains the borrowed reader. Success says
// nothing about private-supervisor readiness or permission to create an owner.
func ProbeOwner(ctx context.Context, store *taskdir.ReadOnlyStore) (infrastartup.StartupReference, error) {
	request, pin, err := ownerrpc.Select(ctx, store, ownerframe.OwnerStatus, infrastartup.StartupReference{})
	if err != nil {
		return infrastartup.StartupReference{}, err
	}
	reply, err := ownerrpc.Classified(ctx, store, pin, request)
	return reply.OwnerRef, err
}
