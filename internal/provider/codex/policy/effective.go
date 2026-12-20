package policy

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	cxauth "github.com/hishamkaram/delegation-layer/internal/provider/codex/auth"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxenv "github.com/hishamkaram/delegation-layer/internal/provider/codex/environment"
	cxdiscovery "github.com/hishamkaram/delegation-layer/internal/provider/codex/policy/discovery"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerpolicysource "github.com/hishamkaram/delegation-layer/internal/provider/policysource"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func EffectivePolicy(request taskspec.TaskRecord, environment cxenv.Profile, now time.Time, managed func() ([]effectivepolicy.PolicySourceDigest, error), runtimeSHA256 string) (effectivepolicy.EffectiveConfig, error) {
	window, err := historicalAuthWindow(request)
	if err != nil {
		return effectivepolicy.EffectiveConfig{}, err
	}
	sources, err := managed()
	if err != nil {
		return effectivepolicy.EffectiveConfig{}, err
	}
	files, err := cxdiscovery.PolicyFiles(request.CanonicalCwd)
	if err != nil {
		return effectivepolicy.EffectiveConfig{}, err
	}
	local, err := emptyConfigSources(files)
	if err != nil {
		return effectivepolicy.EffectiveConfig{}, err
	}
	sources = append(sources, local...)
	auth, err := cxauth.PersonalAuthSource(environment.CodexHome, now, window)
	if err != nil {
		return effectivepolicy.EffectiveConfig{}, err
	}
	sources = append(sources, auth)
	return SealPolicy(request, environment, sources, runtimeSHA256)
}

// historicalAuthWindow returns the finite budget across which the historical
// isolated profile proves that native file authentication will not refresh.
// An unlimited budget has no such window, so it is refused explicitly rather
// than given an invented deadline or moved to the native profile.
func historicalAuthWindow(request taskspec.TaskRecord) (time.Duration, error) {
	budget, err := request.ExecutionBudget()
	if err != nil {
		return 0, fmt.Errorf("%w: a valid finite or unlimited task budget is required: %w", cxcontract.ErrUnsupportedProfile, err)
	}
	window, finite := budget.Finite()
	if !finite {
		return 0, fmt.Errorf("%w: the historical Codex file-authentication profile requires a finite task budget", cxcontract.ErrUnsupportedProfile)
	}
	return window, nil
}

func emptyConfigSources(paths []string) ([]effectivepolicy.PolicySourceDigest, error) {
	var sources []effectivepolicy.PolicySourceDigest
	for _, path := range paths {
		source, readErr := providerpolicysource.ReadPolicySource(path)
		if readErr != nil {
			return nil, fmt.Errorf("%w: %w", cxcontract.ErrUnsupportedProfile, readErr)
		}
		if len(source.Data) != 0 {
			return nil, fmt.Errorf("%w: nonempty system/project configuration: %s", cxcontract.ErrUnsupportedProfile, path)
		}
		receipt := effectivepolicy.PolicySourceDigest{Path: path, Kind: "empty-native-config", Present: source.Present}
		if source.Present {
			receipt.SHA256 = taskdigest.ComputeSHA256(source.Data)
		}
		sources = append(sources, receipt)
	}
	return sources, nil
}

func SealPolicy(request taskspec.TaskRecord, environment cxenv.Profile, sources []effectivepolicy.PolicySourceDigest, runtimeSHA256 string) (effectivepolicy.EffectiveConfig, error) {
	if err := providercontract.ValidateOptionalExecutableSHA256(runtimeSHA256); err != nil {
		return effectivepolicy.EffectiveConfig{}, fmt.Errorf("%w: runtime identity: %w", cxcontract.ErrUnsupportedProfile, err)
	}
	sources = slices.Clone(sources)
	slices.SortFunc(sources, func(a, b effectivepolicy.PolicySourceDigest) int {
		if order := cmp.Compare(a.Path, b.Path); order != 0 {
			return order
		}
		return cmp.Compare(a.Kind, b.Kind)
	})
	profileRevision := cxcontract.ProfileRevision
	if request.Mode == cxcontract.WorkspaceWriteMode {
		profileRevision = cxcontract.WorkspaceWriteProfileRevision
	}
	effective := effectivepolicy.EffectiveConfig{Containment: request.Mode, Approval: "never", Policy: &effectivepolicy.PolicyDetails{
		ProfileRevision: profileRevision, RuntimeSHA256: runtimeSHA256,
		Workspace: request.CanonicalCwd, WritableRoots: slices.Clone(environment.WritableRoots), Sources: sources,
	}}
	encoded, err := controlrecord.MarshalCanonical(effective)
	if err != nil {
		return effectivepolicy.EffectiveConfig{}, err
	}
	effective.Digest = taskdigest.ComputeSHA256(encoded)
	if err = effectivepolicy.ValidateEffectiveConfig(effective); err != nil {
		return effectivepolicy.EffectiveConfig{}, err
	}
	return effective, nil
}
