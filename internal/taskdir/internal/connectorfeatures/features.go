package connectorfeatures

import (
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/task/rootfeature"
	"github.com/hishamkaram/delegation-layer/internal/task/rootrecord"
)

func Mutation(features []string) bool {
	return slices.Contains(features, rootfeature.NamespaceMutationFeature)
}

func Namespace(features []string) bool {
	return slices.Contains(features, rootfeature.NamespaceAdmissionFeature) && Mutation(features)
}

func Workspace(features []string) bool {
	return slices.Contains(features, rootfeature.WorkspaceConstrainedConnectorFeature)
}

func Path(features []string) bool {
	return slices.Contains(features, rootfeature.PathProjectConnectorFeature)
}

func DevicePath(features []string) bool {
	return slices.Contains(features, rootfeature.DevicePathContextFeature)
}

// ActivateNamespace runs only after the mutation lock has been verified or created.
func ActivateNamespace(record *rootrecord.RootRecord, mutationEnabled bool) bool {
	admissionEnabled := slices.Contains(record.RequiredFeatures, rootfeature.NamespaceAdmissionFeature)
	if !admissionEnabled {
		record.RequiredFeatures = append(record.RequiredFeatures, rootfeature.NamespaceAdmissionFeature)
	}
	if !mutationEnabled {
		record.RequiredFeatures = append(record.RequiredFeatures, rootfeature.NamespaceMutationFeature)
	}
	return !admissionEnabled || !mutationEnabled
}

func addWorkspaceConnectorFeatures(record *rootrecord.RootRecord, workspace bool) bool {
	if !workspace {
		return false
	}
	changed := false
	for _, feature := range []string{rootfeature.WorkspaceConstrainedConnectorFeature, rootfeature.PathProjectConnectorFeature} {
		if !slices.Contains(record.RequiredFeatures, feature) {
			record.RequiredFeatures = append(record.RequiredFeatures, feature)
			changed = true
		}
	}
	return changed
}

func devicePathRequested(selection []bool) bool { return len(selection) == 1 && selection[0] }

func addDevicePathConnectorFeatures(record *rootrecord.RootRecord, selection []bool) bool {
	if !devicePathRequested(selection) || DevicePath(record.RequiredFeatures) {
		return false
	}
	record.RequiredFeatures = append(record.RequiredFeatures, rootfeature.DevicePathContextFeature)
	return true
}

func ActivateSelection(record *rootrecord.RootRecord, workspace bool, devicePath []bool) bool {
	changed := addWorkspaceConnectorFeatures(record, workspace || devicePathRequested(devicePath))
	if addDevicePathConnectorFeatures(record, devicePath) {
		changed = true
	}
	return changed
}
