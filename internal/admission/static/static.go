package static

import (
	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// ValidateStatic uses the same gate as Preflight without a catalog observation.
func ValidateStatic(options StaticOptions, root string, request taskspec.TaskRecord) error {
	_, err := evaluate(options, root, request, nil)
	return err
}

func Preflight(options StaticOptions, root string, request taskspec.TaskRecord) (result PreflightResult, resultErr error) {
	registration, lookupErr := options.Catalog.Lookup(request.Provider)
	if lookupErr != nil {
		return result, lookupErr
	}
	return evaluate(options, root, request, &registration.Description)
}

func evaluate(options StaticOptions, root string, request taskspec.TaskRecord, description *providercontract.Description) (result PreflightResult, resultErr error) {
	if validationErr := options.Catalog.ValidateRequest(request); validationErr != nil {
		return result, validationErr
	}
	result.Description = description
	candidate, candidateErr := options.Profiles.Prepare(root, request)
	if candidateErr != nil {
		result.Stage = PreflightStatic
		if description != nil && admissionprofile.PlacementFailed(candidateErr) {
			result.Stage = PreflightPlacement
		}
		return result, candidateErr
	}
	if candidateErr = candidate.ValidateStatePlacement(root); candidateErr != nil {
		result.Stage = PreflightPlacement
		return result, candidateErr
	}
	profile, candidateErr := admissionprofile.Initial(candidate, request)
	if candidateErr != nil {
		result.Stage = PreflightStatic
		return result, candidateErr
	}
	if description == nil {
		return result, nil
	}
	result.ProviderExecutable = profile.Plan.Executable
	if candidate.Inspection != nil && candidate.Inspection.Runtime != nil {
		result.ProviderExecutable = candidate.Inspection.Runtime.Executable
	}
	result.Stage = PreflightReady
	return result, nil
}
