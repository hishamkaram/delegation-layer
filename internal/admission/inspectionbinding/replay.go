// Package inspectionbinding compares the saved and proposed identities for
// admission replay. The operation owns the evidence needed for any upgrade.
package inspectionbinding

import (
	"slices"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	supervisorrunneridentity "github.com/hishamkaram/delegation-layer/internal/supervisor/runneridentity"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/supervisorref"
)

// Requirement is the remaining proof needed to replay a saved binding.
type Requirement uint8

const (
	Incompatible Requirement = iota
	Compatible
	LegacyProof
	ManagedAuthorization
)

// Compare applies after an incomplete markerless reprobe has been ruled out.
// A changed managed worker needs separate journal authorization.
func Compare(root string, saved, current inspectioncontract.Binding) Requirement {
	if sameBinding(saved, current) {
		return Compatible
	}
	if !sameExceptManagedWorker(saved, current) {
		if saved.RunnerOwnership != "" || saved.WorkerExitProof != "" ||
			!supervisorrunneridentity.ManagedInspectionBinding(root, saved) ||
			!supervisorrunneridentity.ManagedInspectionWorkerExecutable(current) ||
			current.WorkerExitProof != inspectioncontract.WorkerExitProofGuardianWaitV1 ||
			!sameBase(saved, current) {
			return Incompatible
		}
		return LegacyProof
	}
	if sameWorker(saved, current) {
		return Compatible
	}
	return ManagedAuthorization
}

// CanReprobe identifies markerless runtime bindings that may be refreshed
// only after the caller establishes that the journal is still incomplete.
func CanReprobe(saved, current inspectioncontract.Binding) bool {
	return saved.DefinitionRevision == providercontract.RuntimeInspectionRevision &&
		current.DefinitionRevision == providercontract.RuntimeInspectionRevision &&
		saved.CapabilitySHA256 == "" && current.CapabilitySHA256 != "" &&
		(saved.RunnerOwnership == "" || saved.RunnerOwnership == current.RunnerOwnership) &&
		saved.WorkerExitProof == current.WorkerExitProof &&
		sameWorker(saved, current) &&
		supervisorref.SameSupervisorIdentity(saved.Supervisor, current.Supervisor) &&
		sameEnvironment(saved, current)
}

func sameBinding(left, right inspectioncontract.Binding) bool {
	return sameBase(left, right) &&
		(left.RunnerOwnership == right.RunnerOwnership || left.RunnerOwnership == "") &&
		left.WorkerExitProof == right.WorkerExitProof &&
		sameWorker(left, right)
}

func sameWorker(left, right inspectioncontract.Binding) bool {
	return left.WorkerExecutable == right.WorkerExecutable && left.WorkerSHA256 == right.WorkerSHA256
}

func sameBase(left, right inspectioncontract.Binding) bool {
	return sameEnvironment(left, right) &&
		supervisorref.SameSupervisorIdentity(left.Supervisor, right.Supervisor) &&
		sameDefinition(left, right)
}

func sameEnvironment(left, right inspectioncontract.Binding) bool {
	leftEnvironmentRecorded := left.EnvironmentRecorded || len(left.Environment) > 0
	rightEnvironmentRecorded := right.EnvironmentRecorded || len(right.Environment) > 0
	return leftEnvironmentRecorded == rightEnvironmentRecorded && slices.Equal(left.Environment, right.Environment)
}

func sameDefinition(left, right inspectioncontract.Binding) bool {
	if left.DefinitionRevision == providercontract.RuntimeInspectionRevision && right.DefinitionRevision == providercontract.RuntimeInspectionRevision {
		return sameRuntimeDefinition(left, right)
	}
	return sameExactDefinition(left, right)
}

func sameRuntimeDefinition(left, right inspectioncontract.Binding) bool {
	// Only bindings carrying the runtime-only capability contract may relax
	// executable identity. A mixed native/runtime binding without that marker
	// remains exact so native command and helper changes cannot be silently
	// reused.
	if left.CapabilitySHA256 != "" && right.CapabilitySHA256 != "" {
		return left.CapabilitySHA256 == right.CapabilitySHA256
	}
	return sameExactDefinition(left, right)
}

func sameExactDefinition(left, right inspectioncontract.Binding) bool {
	return left.DefinitionRevision == right.DefinitionRevision &&
		left.DefinitionSHA256 == right.DefinitionSHA256 &&
		left.HelperExecutable == right.HelperExecutable &&
		left.HelperSHA256 == right.HelperSHA256
}

func sameExceptManagedWorker(saved, current inspectioncontract.Binding) bool {
	return saved.RunnerOwnership == taskmeta.RunnerOwnershipManaged &&
		current.RunnerOwnership == taskmeta.RunnerOwnershipManaged &&
		saved.WorkerExitProof == current.WorkerExitProof &&
		sameBase(saved, current)
}
