package workspaceread

import (
	"context"
	"errors"
	"path/filepath"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/projecttoken"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/projectdir"
)

func Inspect(ctx context.Context, root, expectedRoot, directory string, registry predicate.Registry) (canonical, token string, resultErr error) {
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return "", "", err
	}
	_, canonical, err = config.ValidateDirectories(root, absolute)
	if err != nil {
		return "", "", err
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, registry)
	if err != nil {
		return "", "", err
	}
	defer func() { resultErr = errors.Join(resultErr, reader.Close()) }()
	observation, err := reader.InspectConnectorContext(ctx, "")
	if err != nil {
		return "", "", err
	}
	if observation.RootToken != expectedRoot {
		return "", "", taskfault.ErrIdentityMismatch
	}
	if !slices.Contains(observation.Features, rootfeature.PathProjectConnectorFeature) {
		return "", "", taskdir.ErrConnectorDisabled
	}
	identity, err := projectdir.ObservePath(ctx, canonical)
	if err != nil {
		return "", "", err
	}
	token, err = projecttoken.Encode(identity)
	return canonical, token, err
}
