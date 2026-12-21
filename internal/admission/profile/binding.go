package profile

import (
	"slices"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func ValidatePendingRuntimeCandidate(candidate providercandidate.ProfileCandidate, meta taskmeta.MetaRecord) error {
	if candidate.Admit == nil || candidate.Inspection == nil || !candidate.Inspection.RuntimeOnly() {
		return taskfault.ErrIdentityMismatch
	}
	capability, err := providerinspection.RuntimeCapabilityDigest(*candidate.Inspection)
	if err != nil || capability != meta.RuntimePreflightSHA256 || !meta.EnvironmentRecorded ||
		!slices.Equal(candidate.Inspection.Environment, meta.Environment) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func matchPreparedProfile(candidate providercandidate.ProfileCandidate, profile providerprofile.PreparedProfile, req taskspec.TaskRecord, meta taskmeta.MetaRecord) error {
	if candidate.Inspection != nil && candidate.Inspection.Runtime != nil {
		return profile.MatchesWithRuntimeRefresh(req, meta)
	}
	return profile.Matches(req, meta)
}
