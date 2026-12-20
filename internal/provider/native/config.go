package native

import (
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// NativeProfileRevision identifies profiles that leave configuration to the provider.
const NativeProfileRevision = "native-permissions-v1"

// HasNativeProfile reports whether meta records a provider-owned native
// profile. Records without a policy, and records of any other profile
// revision, keep their historical preparation path.
func HasNativeProfile(meta taskmeta.MetaRecord) bool {
	return meta.EffectiveConfig.Policy != nil && meta.EffectiveConfig.Policy.ProfileRevision == NativeProfileRevision
}

// NativeEffectiveConfig records the requested native permission mode and runtime
// identity. It makes no claim to inventory or independently enforce user policy.
func NativeEffectiveConfig(request taskspec.TaskRecord, roots []string, runtimeSHA256, approval string) (effectivepolicy.EffectiveConfig, error) {
	return NativeEffectiveConfigForRevision(request, roots, runtimeSHA256, approval, NativeProfileRevision)
}

// NativeEffectiveConfigForRevision records a provider-owned native profile
// under an adapter-owned profile revision. An adapter uses it when its native
// launch dialect must be persisted separately from NativeProfileRevision.
func NativeEffectiveConfigForRevision(request taskspec.TaskRecord, roots []string, runtimeSHA256, approval, profileRevision string) (effectivepolicy.EffectiveConfig, error) {
	writable := slices.Clone(roots)
	slices.Sort(writable)
	effective := effectivepolicy.EffectiveConfig{
		Containment: request.Mode,
		Approval:    approval,
		Policy: &effectivepolicy.PolicyDetails{
			ProfileRevision: profileRevision,
			RuntimeSHA256:   runtimeSHA256,
			Workspace:       request.CanonicalCwd,
			WritableRoots:   slices.Compact(writable),
		},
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
