package rootfeature

import (
	"fmt"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskrootbinding "github.com/hishamkaram/delegation-layer/internal/task/rootbinding"
)

// NamespaceAdmissionFeature requires every writer to use root-scoped ID exclusion.
const NamespaceAdmissionFeature = "namespace-admission-v1"

// NamespaceMutationFeature excludes membership mutation independently of live tasks.
const NamespaceMutationFeature = "namespace-mutation-lease-v1"

// WorkspaceConstrainedConnectorFeature prevents older writers from ignoring
// the approved workspace identity frozen in a guarded request.
const WorkspaceConstrainedConnectorFeature = "workspace-constrained-connector-v1"

// PathProjectConnectorFeature fences older writers from path-bound task records.
const PathProjectConnectorFeature = "connector-path-project-v1"

const DevicePathContextFeature = "device-path-context-v1"

// TaskRetentionFeature marks a root whose closed task history may have been
// retired. Binaries that do not know it refuse the root instead of reading an
// absent task as never created and admitting its ID again.
const TaskRetentionFeature = "task-retention-v1"

func ValidateRequired(features []string) error {
	// TaskRetentionFeature is independent of the connector features: its ID
	// fence and per-ID exclusion apply to every root that activates it.
	knownFeatures := []string{NamespaceAdmissionFeature, NamespaceMutationFeature, WorkspaceConstrainedConnectorFeature, PathProjectConnectorFeature, taskrootbinding.RootContextBindingFeature, DevicePathContextFeature, TaskRetentionFeature}
	for _, feature := range features {
		if !slices.Contains(knownFeatures, feature) {
			return fmt.Errorf("%w: required feature %q", recordfault.ErrUnsupportedSchema, feature)
		}
	}
	if slices.Contains(features, WorkspaceConstrainedConnectorFeature) && (!slices.Contains(features, NamespaceAdmissionFeature) || !slices.Contains(features, NamespaceMutationFeature)) {
		return fmt.Errorf("%w: workspace constraint requires connector namespace features", recordfault.ErrUnsupportedSchema)
	}
	if slices.Contains(features, PathProjectConnectorFeature) && (!slices.Contains(features, WorkspaceConstrainedConnectorFeature) || !slices.Contains(features, NamespaceAdmissionFeature) || !slices.Contains(features, NamespaceMutationFeature)) {
		return fmt.Errorf("%w: path project requires connector namespace and workspace features", recordfault.ErrUnsupportedSchema)
	}
	if slices.Contains(features, DevicePathContextFeature) && !slices.Contains(features, PathProjectConnectorFeature) {
		return fmt.Errorf("%w: device path context requires path project support", recordfault.ErrUnsupportedSchema)
	}
	return nil
}
