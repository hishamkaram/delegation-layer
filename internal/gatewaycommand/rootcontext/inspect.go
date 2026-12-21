package rootcontext

import (
	"context"
	"errors"
	"os"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"
	"github.com/hishamkaram/delegation-layer/internal/taskdir/connectorfacts"
	taskstatepath "github.com/hishamkaram/delegation-layer/internal/tasklifecycle/statepath"
)

var (
	ErrOfflineCutoverRequired       = errors.New("root_cutover_required")
	ErrRootExists                   = errors.New("root_exists")
	ErrDevicePathActivationRequired = errors.New("device_path_activation_required")
)

// rootContext opens the normal selected Native authority. Creation is an
// exclusive namespace publication; an existing root is never auto-upgraded.
func Inspect(ctx context.Context, rawRoot string, registry predicate.Registry, create bool, devicePath ...bool) (root string, observation connectorfacts.ConnectorContextObservation, resultErr error) {
	root, err := taskstatepath.ResolveRoot(rawRoot)
	if err != nil {
		return "", observation, err
	}
	reader, err := taskdir.OpenReadOnlyStoreContext(ctx, root, registry)
	if err != nil && create && task.RecordAbsent(err) {
		store, initializeErr := taskdir.InitializeConnectorStoreContext(ctx, root, registry, true, devicePath...)
		if initializeErr != nil {
			if errors.Is(initializeErr, os.ErrExist) {
				return root, observation, errors.Join(ErrRootExists, initializeErr)
			}
			return root, observation, initializeErr
		}
		if closeErr := store.Close(); closeErr != nil {
			return root, observation, closeErr
		}
		reader, err = taskdir.OpenReadOnlyStoreContext(ctx, root, registry)
	}
	if err != nil {
		return root, observation, err
	}
	defer func() { resultErr = errors.Join(resultErr, reader.Close()) }()
	observation, err = reader.InspectConnectorContext(ctx, "")
	if err != nil {
		return root, observation, err
	}
	for _, feature := range []string{rootfeature.NamespaceAdmissionFeature, rootfeature.NamespaceMutationFeature, rootfeature.WorkspaceConstrainedConnectorFeature, rootfeature.PathProjectConnectorFeature} {
		if !slices.Contains(observation.Features, feature) {
			return root, observation, ErrOfflineCutoverRequired
		}
	}
	if len(devicePath) == 1 && devicePath[0] && !slices.Contains(observation.Features, rootfeature.DevicePathContextFeature) {
		return root, observation, ErrDevicePathActivationRequired
	}
	return root, observation, nil
}
