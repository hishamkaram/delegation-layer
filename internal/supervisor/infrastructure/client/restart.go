package client

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerrpc"
	infrarestart "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/restart"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ReadRuntimeRestartPreflight contacts the selected current resident once.
// Expected zero selects the current startup; a nonzero value never falls back.
func ReadRuntimeRestartPreflight(ctx context.Context, reader *taskdir.ReadOnlyStore, expected infrastartup.StartupReference) (infrarestart.RuntimeRestartPreflight, error) {
	request, pin, err := ownerrpc.Select(ctx, reader, ownerframe.OwnerRuntimeRestartPreflight, expected)
	if err != nil {
		return infrarestart.RuntimeRestartPreflight{}, err
	}
	reply, err := ownerrpc.Classified(ctx, reader, pin, request)
	return reply.RestartPreflight, err
}
