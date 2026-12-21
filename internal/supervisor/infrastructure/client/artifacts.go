package client

import (
	"context"

	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerframe"
	"github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/internal/ownerrpc"
	infrastartup "github.com/hishamkaram/delegation-layer/internal/supervisor/infrastructure/startup"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
)

// ReadOwnerArtifacts reads the current exact owner's immutable startup selection.
// It reports record facts only; the caller owns installed-helper availability policy.
func ReadOwnerArtifacts(ctx context.Context, reader *taskdir.ReadOnlyStore, expected infrastartup.StartupReference) (infrastartup.Artifacts, error) {
	if err := expected.Validate(); err != nil {
		return infrastartup.Artifacts{}, err
	}
	request, pin, err := ownerrpc.Select(ctx, reader, ownerframe.OwnerStatus, expected)
	if err != nil {
		return infrastartup.Artifacts{}, err
	}
	intent, _, _, err := ownerrpc.Records(ctx, reader, pin, request)
	if err != nil {
		return infrastartup.Artifacts{}, err
	}
	return intent.Inputs.Artifacts, nil
}
