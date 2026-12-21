package candidate

import (
	"fmt"

	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task/launchfiles"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func normalizeCatalogProfile(request taskspec.TaskRecord, profile providerprofile.PreparedProfile, admission bool) (providerprofile.PreparedProfile, error) {
	var err error
	profile.Plan.InputFiles, err = launchfiles.NormalizeInputFiles(profile.Plan.InputFiles)
	if err != nil {
		return providerprofile.PreparedProfile{}, fmt.Errorf("%w: invalid prepared input files: %w", providercontract.ErrProfileUnavailable, err)
	}
	profile.Plan.OutputArtifacts, err = launchfiles.NormalizeOutputArtifacts(profile.Plan.OutputArtifacts)
	if err != nil {
		return providerprofile.PreparedProfile{}, fmt.Errorf("%w: invalid prepared output artifacts: %w", providercontract.ErrProfileUnavailable, err)
	}
	if err = launchfiles.ValidateInputOutputBindings(profile.Plan.InputFiles, profile.Plan.OutputArtifacts); err != nil {
		return providerprofile.PreparedProfile{}, fmt.Errorf("%w: invalid prepared artifact bindings: %w", providercontract.ErrProfileUnavailable, err)
	}
	if err = launchfiles.ValidateOutputArtifacts(profile.Plan.OutputArtifacts, profile.Plan.OutputWriterContract); err != nil {
		return providerprofile.PreparedProfile{}, fmt.Errorf("%w: invalid prepared output contract: %w", providercontract.ErrProfileUnavailable, err)
	}
	validate := profile.Validate
	if admission {
		validate = profile.ValidateAdmission
	}
	if err = validate(request); err != nil {
		return providerprofile.PreparedProfile{}, fmt.Errorf("%w: invalid finalized profile: %w", providercontract.ErrProfileUnavailable, err)
	}
	return providerprofile.Clone(profile), nil
}
