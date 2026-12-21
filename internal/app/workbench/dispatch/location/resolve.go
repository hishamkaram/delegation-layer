package location

import (
	"context"
	"errors"

	"github.com/hishamkaram/delegation-layer/internal/app/commandinput"
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	workspaceresource "github.com/hishamkaram/delegation-layer/internal/workspace/resource"
)

func Resolve(ctx context.Context, a commandinput.Values, root string, registry func() predicate.Registry) (string, error) {
	if a.WorkspaceID == "" {
		_, cwd, err := config.ValidateDirectories(root, a.Cwd)
		return cwd, err
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, registry())
	if err != nil {
		return "", err
	}
	request, readErr := workspaceresource.ReadResourceRequest(ctx, reader, a.WorkspaceID)
	return request.SourceCwd, errors.Join(readErr, reader.Close())
}
