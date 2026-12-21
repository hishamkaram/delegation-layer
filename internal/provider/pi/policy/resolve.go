package policy

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pienv "github.com/hishamkaram/delegation-layer/internal/provider/pi/environment"
	piauth "github.com/hishamkaram/delegation-layer/internal/provider/pi/policy/auth"
	pimodel "github.com/hishamkaram/delegation-layer/internal/provider/pi/policy/model"
	pisettings "github.com/hishamkaram/delegation-layer/internal/provider/pi/policy/settings"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// effectivePolicy records the caller-selected native Pi mode, runtime roots,
// and nonsecret native source observations. It intentionally contains no
// release claim or credential material.
func EffectivePolicy(request taskspec.TaskRecord, environment pienv.Profile, runtimeSHA256 string, sources []effectivepolicy.PolicySourceDigest) (effectivepolicy.EffectiveConfig, error) {
	if request.Mode != picontract.ModeReadOnly || request.CanonicalCwd == "" || providercontract.ValidateOptionalExecutableSHA256(runtimeSHA256) != nil {
		return effectivepolicy.EffectiveConfig{}, fmt.Errorf("%w: invalid Pi policy inputs", picontract.ErrUnsupportedProfile)
	}
	sources = slices.Clone(sources)
	slices.SortFunc(sources, func(left, right effectivepolicy.PolicySourceDigest) int {
		if order := cmp.Compare(left.Path, right.Path); order != 0 {
			return order
		}
		return cmp.Compare(left.Kind, right.Kind)
	})
	details := &effectivepolicy.PolicyDetails{
		ProfileRevision: picontract.ProfileRevision,
		RuntimeSHA256:   runtimeSHA256,
		Workspace:       request.CanonicalCwd,
		WritableRoots:   slices.Clone(environment.WritableRoots),
		Sources:         sources,
	}
	effective := effectivepolicy.EffectiveConfig{
		Containment: request.Mode,
		Approval:    "caller-selected",
		Policy:      details,
	}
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

func InspectPolicySources(agentDir, workspace string) ([]effectivepolicy.PolicySourceDigest, error) {
	models, err := pimodel.Inspect(agentDir)
	if err != nil {
		return nil, err
	}
	auth, err := piauth.Inspect(agentDir)
	if err != nil {
		return nil, err
	}
	globalSettings, err := pisettings.Inspect(filepath.Join(agentDir, "settings.json"), pisettings.GlobalKind)
	if err != nil {
		return nil, err
	}
	projectSettings, err := pisettings.Inspect(filepath.Join(workspace, ".pi", "settings.json"), pisettings.ProjectKind)
	if err != nil {
		return nil, err
	}
	sources := []effectivepolicy.PolicySourceDigest{models, auth, globalSettings, projectSettings}
	slices.SortFunc(sources, func(left, right effectivepolicy.PolicySourceDigest) int {
		if order := cmp.Compare(left.Path, right.Path); order != 0 {
			return order
		}
		return cmp.Compare(left.Kind, right.Kind)
	})
	return sources, nil
}
