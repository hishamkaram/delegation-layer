package profile

import (
	"slices"

	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
)

// Clone isolates factory storage and each finalization result.
func Clone(profile PreparedProfile) PreparedProfile {
	profile.Plan.Arguments = slices.Clone(profile.Plan.Arguments)
	profile.Plan.Environment = slices.Clone(profile.Plan.Environment)
	profile.Plan.InputFiles = slices.Clone(profile.Plan.InputFiles)
	profile.Plan.OutputArtifacts = slices.Clone(profile.Plan.OutputArtifacts)
	profile.WritableRoots = slices.Clone(profile.WritableRoots)
	profile.Effective = effectivepolicy.CloneEffectiveConfig(profile.Effective)
	return profile
}
