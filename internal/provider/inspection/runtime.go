package inspection

import (
	"fmt"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	"github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
)

// RuntimeProbeDefinition is the data-only description of a provider CLI
// capability probe. The inspection worker owns every process started from it.
// ExecutableSHA256 is an optional historical observation and is never
// verified. VersionArgs is stored contract data that keeps historical
// definition and capability digests reconstructable; it is never executed.
type RuntimeProbeDefinition struct {
	Executable       string   `json:"executable"`
	ExecutableSHA256 string   `json:"executable_sha256"`
	Directory        string   `json:"directory"`
	DirectoryBase64  string   `json:"directory_base64,omitempty"`
	Environment      []string `json:"environment"`
	VersionArgs      []string `json:"version_args,omitempty"`
	HelpArgs         []string `json:"help_args"`
	RequiredFlags    []string `json:"required_flags"`
}

type runtimeCapabilityContract struct {
	Revision        string   `json:"revision"`
	Directory       string   `json:"directory"`
	DirectoryBase64 string   `json:"directory_base64,omitempty"`
	Environment     []string `json:"environment"`
	OutputLimit     int64    `json:"output_limit"`
	VersionArgs     []string `json:"version_args,omitempty"`
	HelpArgs        []string `json:"help_args"`
	RequiredFlags   []string `json:"required_flags"`
}

type runtimeIndependentProbeContract struct {
	Directory       string   `json:"directory"`
	DirectoryBase64 string   `json:"directory_base64,omitempty"`
	Environment     []string `json:"environment"`
	VersionArgs     []string `json:"version_args,omitempty"`
	HelpArgs        []string `json:"help_args"`
	RequiredFlags   []string `json:"required_flags"`
}

type runtimeIndependentInspectionContract struct {
	Models           *providermodels.ModelDiscoveryDefinition `json:"models,omitempty"`
	Revision         string                                   `json:"revision"`
	Executable       string                                   `json:"executable"`
	ExecutableSHA256 string                                   `json:"executable_sha256"`
	Arguments        []string                                 `json:"arguments"`
	Directory        string                                   `json:"directory"`
	DirectoryBase64  string                                   `json:"directory_base64,omitempty"`
	Environment      []string                                 `json:"environment"`
	OutputLimit      int64                                    `json:"output_limit"`
	Runtime          *runtimeIndependentProbeContract         `json:"runtime,omitempty"`
	Remote           *HTTPInspectionDefinition                `json:"remote,omitempty"`
}

// RuntimeCapabilityDigest returns the stable identity of the capability
// contract while excluding the provider executable path and bytes. It binds
// the command shape and bounded launch context, so a replay cannot silently
// reuse a proof after the adapter changes its required flags.
func RuntimeCapabilityDigest(definition InspectionDefinition) (string, error) {
	snapshot, _, err := definition.Snapshot()
	if err != nil || snapshot.Runtime == nil {
		return "", fmt.Errorf("%w: runtime capability contract", contract.ErrProfileUnavailable)
	}
	contract := runtimeCapabilityContract{
		Revision: snapshot.Revision, Directory: snapshot.Directory, Environment: append([]string(nil), snapshot.Environment...),
		OutputLimit: snapshot.OutputLimit, VersionArgs: append([]string(nil), snapshot.Runtime.VersionArgs...), HelpArgs: append([]string(nil), snapshot.Runtime.HelpArgs...), RequiredFlags: append([]string(nil), snapshot.Runtime.RequiredFlags...),
	}
	data, err := controlrecord.MarshalCanonical(contract)
	if err != nil {
		return "", err
	}
	return taskdigest.ComputeSHA256(data), nil
}

// RuntimeInspectionContractDigest returns the inspection contract with runtime
// executable identity removed. Runtime-only definitions retain the historical
// capability digest format for journal compatibility; mixed definitions also
// bind their native command and remote projection shape.
func RuntimeInspectionContractDigest(definition InspectionDefinition) (string, error) {
	snapshot, _, err := definition.Snapshot()
	if err != nil || snapshot.Runtime == nil {
		return "", fmt.Errorf("%w: runtime inspection contract", contract.ErrProfileUnavailable)
	}
	if snapshot.Models == nil && len(snapshot.Arguments) == 0 && snapshot.Project == nil && snapshot.Remote == nil {
		return RuntimeCapabilityDigest(snapshot)
	}
	contract := runtimeIndependentInspectionContract{
		Models: snapshot.Models, Revision: snapshot.Revision, Executable: snapshot.Executable, ExecutableSHA256: snapshot.ExecutableSHA256,
		Arguments: append([]string(nil), snapshot.Arguments...), Directory: snapshot.Directory,
		Environment: append([]string(nil), snapshot.Environment...), OutputLimit: snapshot.OutputLimit,
		Runtime: &runtimeIndependentProbeContract{
			Directory: snapshot.Runtime.Directory, Environment: append([]string(nil), snapshot.Runtime.Environment...),
			VersionArgs: append([]string(nil), snapshot.Runtime.VersionArgs...), HelpArgs: append([]string(nil), snapshot.Runtime.HelpArgs...), RequiredFlags: append([]string(nil), snapshot.Runtime.RequiredFlags...),
		},
		Remote: snapshot.Remote,
	}
	if snapshot.ProviderExecutable() {
		// Some legacy mixed definitions add a native projection to the runtime
		// command without changing the top-level executable fields. Those fields
		// are provider identity, not native inspection contract.
		contract.Executable = ""
		contract.ExecutableSHA256 = ""
	}
	data, err := controlrecord.MarshalCanonical(contract)
	if err != nil {
		return "", err
	}
	return taskdigest.ComputeSHA256(data), nil
}

// NewRuntimeInspectionDefinition builds a runtime-only inspection definition
// from static executable discovery. The duplicated top-level executable
// fields preserve the existing inspection binding record; Runtime carries the
// capability-specific command contract.
func NewRuntimeInspectionDefinition(info providercli.CLIInfo, directory string, environment []string, capability contract.RuntimeCapability) (InspectionDefinition, error) {
	definition := InspectionDefinition{
		Revision:         contract.RuntimeInspectionRevision,
		Executable:       info.Path,
		ExecutableSHA256: info.SHA256,
		Directory:        directory,
		Environment:      append([]string(nil), environment...),
		OutputLimit:      MaxInspectionOutput,
		Runtime: &RuntimeProbeDefinition{
			Executable:       info.Path,
			ExecutableSHA256: info.SHA256,
			Directory:        directory,
			Environment:      append([]string(nil), environment...),
			VersionArgs:      append([]string(nil), capability.VersionArgs...),
			HelpArgs:         append([]string(nil), capability.HelpArgs...),
			RequiredFlags:    append([]string(nil), capability.RequiredFlags...),
		},
	}
	if definition.Environment == nil {
		definition.Environment = []string{}
	}
	if definition.Runtime.Environment == nil {
		definition.Runtime.Environment = []string{}
	}
	snapshot, _, err := definition.Snapshot()
	return snapshot, err
}
