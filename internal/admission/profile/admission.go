package profile

import (
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func ProfileForAdmission(candidate providercandidate.ProfileCandidate, req taskspec.TaskRecord, deferRuntime bool) (providerprofile.PreparedProfile, error) {
	if deferRuntime {
		return candidate.AdmissionProfile(req)
	}
	return Initial(candidate, req)
}
