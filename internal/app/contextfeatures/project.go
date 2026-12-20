package contextfeatures

import (
	"slices"

	controlresponse "github.com/hishamkaram/delegation-layer/internal/app/response"

	"github.com/hishamkaram/delegation-layer/internal/task/connectorfeature"
	taskpermission "github.com/hishamkaram/delegation-layer/internal/task/permission"
)

// compiledNativeFeatures is the single executable feature projection. These
// capabilities never become persisted root-format requirements.
func compiledNativeFeatures() []string {
	features := []string{"task-observe-v1", "task-read-v1", "task-history-v1", "task-events-v1", "task-log-range-v1", "native-catalog-read-v1"}
	return append(features, connectorfeature.DeviceFilesystemFeature, connectorfeature.BytePathContextFeature, taskpermission.GatewayPermissionDefaultFeature)
}

// Executable capabilities are a public projection, not persisted root format
// requirements. Only successful public context inspection calls this helper.
func Project(response *controlresponse.Envelope, includeNative bool) {
	if response.Connector == nil {
		return
	}
	projected := *response.Connector
	projected.Features = slices.Clone(projected.Features)
	features := []string{connectorfeature.WorkspaceFilesystemFeature, connectorfeature.NativeExecutionOptionsFeature, connectorfeature.ProjectTokenSHA256Feature, connectorfeature.GuardedContinuationFeature, connectorfeature.ScopedModelDiscoveryFeature, connectorfeature.OriginBindingFeature, connectorfeature.ExecutionBudgetFeature}
	if includeNative {
		features = append(features, compiledNativeFeatures()...)
	}
	for _, feature := range features {
		if !slices.Contains(projected.Features, feature) {
			projected.Features = append(projected.Features, feature)
		}
	}
	response.Connector = &projected
}
