package inspectionbinding

import (
	"context"
	"errors"
	"slices"

	inspectioncontract "github.com/hishamkaram/delegation-layer/internal/inspection/contract"
	inspectionop "github.com/hishamkaram/delegation-layer/internal/inspection/operation"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	"github.com/hishamkaram/delegation-layer/internal/task"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// validateInspectionCandidate binds the reconstructed compiled definition and
// full immutable task to existing evidence. Runtime-only provider identity is
// refreshed by the current capability probe; the inspection worker identity
// remains separately bound. It never reads native credentials.
func ValidateInspectionCandidate(ctx context.Context, operation *inspectionop.Operation, req taskspec.TaskRecord, candidate providercandidate.ProfileCandidate) error {
	if operation == nil || candidate.Inspection == nil {
		return task.ErrEvidenceFault
	}
	record := operation.Request()
	definition, digest, err := Snapshot(*candidate.Inspection, record.Binding)
	if err != nil {
		return err
	}
	if err = validateInspectionTaskBinding(record, req, definition); err != nil {
		return err
	}
	if definition.Runtime == nil {
		return validateStaticInspectionCandidate(record, definition, digest)
	}
	if definition.RuntimeOnly() {
		return validateRuntimeInspectionCandidate(ctx, operation, record, req, definition, digest)
	}
	if err = validateMixedInspectionCandidate(ctx, operation, record, definition, digest); err != nil {
		return err
	}
	return nil
}

func validateMixedInspectionCandidate(ctx context.Context, operation *inspectionop.Operation, record inspectioncontract.RequestRecord, definition providerinspection.InspectionDefinition, digest string) error {
	if !definition.ProviderExecutable() && !HelperMatches(record.Binding, definition) {
		return task.ErrEvidenceFault
	}
	if !slices.Equal(record.Binding.Environment, definition.Environment) {
		return task.ErrEvidenceFault
	}
	if record.Binding.CapabilitySHA256 != "" {
		capability, capabilityErr := providerinspection.RuntimeInspectionContractDigest(definition)
		if capabilityErr != nil || capability != record.Binding.CapabilitySHA256 {
			return task.ErrEvidenceFault
		}
	}
	if record.Binding.DefinitionSHA256 == digest {
		return nil
	}
	return validateHistoricalRuntimeDefinition(ctx, operation, record.Binding.DefinitionSHA256, definition)
}

func validateHistoricalRuntimeDefinition(ctx context.Context, operation *inspectionop.Operation, expectedDigest string, definition providerinspection.InspectionDefinition) error {
	proof, err := operation.ReadProofContext(ctx)
	if errors.Is(err, prooferr.ErrUncertainDurability) {
		return err
	}
	if err != nil {
		return task.ErrEvidenceFault
	}
	facts, err := providerfacts.DecodeInspectionFacts(proof)
	if err != nil || facts.Runtime == nil {
		return task.ErrEvidenceFault
	}
	if definition.RuntimeOnly() {
		if facts.Native != nil {
			return task.ErrEvidenceFault
		}
		capability, capabilityErr := providerinspection.RuntimeCapabilityDigest(definition)
		if capabilityErr == nil && facts.Runtime.CapabilitySHA256 == capability {
			return nil
		}
	}
	replayed := definition
	runtime := *definition.Runtime
	runtime.Executable = facts.Runtime.Executable
	runtime.ExecutableSHA256 = facts.Runtime.SHA256
	replayed.Runtime = &runtime
	if definition.ProviderExecutable() {
		replayed.Executable = facts.Runtime.Executable
		replayed.ExecutableSHA256 = facts.Runtime.SHA256
	}
	if _, digest, snapshotErr := replayed.Snapshot(); snapshotErr != nil || digest != expectedDigest {
		return task.ErrEvidenceFault
	}
	return nil
}

func validateRuntimeInspectionCandidate(ctx context.Context, operation *inspectionop.Operation, record inspectioncontract.RequestRecord, req taskspec.TaskRecord, definition providerinspection.InspectionDefinition, digest string) error {
	if definition.Directory != req.CanonicalCwd || !slices.Equal(record.Binding.Environment, definition.Environment) {
		return task.ErrEvidenceFault
	}
	capabilitySHA, err := providerinspection.RuntimeCapabilityDigest(definition)
	if err != nil {
		return task.ErrEvidenceFault
	}
	if record.Binding.CapabilitySHA256 != "" {
		if record.Binding.CapabilitySHA256 != capabilitySHA {
			return task.ErrEvidenceFault
		}
		return nil
	}
	if record.Binding.DefinitionSHA256 == digest {
		return nil
	}
	if definition.RuntimeOnly() {
		_, _, completionErr := operation.ReadCompletedContext(ctx)
		if task.RecordAbsent(completionErr) {
			// A markerless historical journal has no persisted capability
			// contract. Its current worker is the fresh supervised probe, so
			// allow the probe to establish the current contract in its facts.
			return nil
		}
		if errors.Is(completionErr, prooferr.ErrUncertainDurability) {
			return completionErr
		}
	}
	// Older runtime journals predate CapabilitySHA256. Reconstruct the
	// historical definition using the provider identity in the sealed proof so
	// a changed help/flag contract cannot become authoritative merely because
	// the current probe succeeds.
	if err = validateHistoricalRuntimeDefinition(ctx, operation, record.Binding.DefinitionSHA256, definition); err != nil {
		if errors.Is(err, prooferr.ErrUncertainDurability) {
			return err
		}
		return task.ErrEvidenceFault
	}
	return nil
}
