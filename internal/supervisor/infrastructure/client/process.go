package client

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerrpc"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ObserveOwnerProcess authenticates the resident and returns its recorded native
// incarnation. Callers must validate that incarnation around placement reads.
func ObserveOwnerProcess(ctx context.Context, reader *taskdir.ReadOnlyStore) (infrastartup.ProcessIdentity, error) {
	reference, err := ProbeOwner(ctx, reader)
	if err != nil {
		return infrastartup.ProcessIdentity{}, err
	}
	request, pin, err := ownerrpc.Select(ctx, reader, ownerframe.OwnerStatus, reference)
	if err != nil {
		return infrastartup.ProcessIdentity{}, err
	}
	_, assumption, _, err := ownerrpc.Records(ctx, reader, pin, request)
	if err != nil {
		return infrastartup.ProcessIdentity{}, err
	}
	return assumption.Process, nil
}
