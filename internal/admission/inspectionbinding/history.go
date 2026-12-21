package inspectionbinding

import (
	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	execidentity "github.com/hishamkaram/delegation-layer/internal/task/executable"
)

// Snapshot restores the saved definition data to reconstruct the exact
// snapshot without reading a program, preserving every other definition field.
func Snapshot(definition providerinspection.InspectionDefinition, saved inspectioncontract.Binding) (providerinspection.InspectionDefinition, string, error) {
	if saved.ExecutableIdentity == "" && definition.ExecutableSHA256 == "" && !definition.ProviderExecutable() && definition.Executable == saved.HelperExecutable {
		definition.ExecutableSHA256 = saved.HelperSHA256
	}
	return definition.Snapshot()
}

// HelperMatches preserves the exact historical digest when the binding
// predates installed-path identity.
func HelperMatches(saved inspectioncontract.Binding, definition providerinspection.InspectionDefinition) bool {
	return saved.HelperExecutable == definition.Executable &&
		(saved.ExecutableIdentity == execidentity.ExecutableIdentityInstalledPathV1 || saved.HelperSHA256 == definition.ExecutableSHA256)
}

// ReplayView carries forward the verified request's historical identity.
// It leaves the current worker selection subject to Compare and authorization.
func ReplayView(saved, current inspectioncontract.Binding) inspectioncontract.Binding {
	current.DefinitionSHA256 = saved.DefinitionSHA256
	if saved.ExecutableIdentity == "" {
		current.ExecutableIdentity = ""
		current.HelperSHA256 = saved.HelperSHA256
		current.WorkerSHA256 = saved.WorkerSHA256
	}
	return current
}
