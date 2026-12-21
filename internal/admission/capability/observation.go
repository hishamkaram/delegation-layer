package capability

import (
	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func Observe(describe ProviderDescriptionReader, req taskspec.TaskRecord, candidate providercandidate.ProfileCandidate, profile providerprofile.PreparedProfile) (CapabilityEvidence, error) {
	if describe == nil {
		return CapabilityEvidence{}, admissionfailure.WithStage("select-provider", task.ErrEvidenceFault)
	}
	description, err := describe(req.Provider)
	if err != nil {
		return CapabilityEvidence{}, admissionfailure.WithStage("select-provider", err)
	}
	return CapabilityEvidence{Description: description, Runtime: RuntimeCapabilityFor(candidate, profile)}, nil
}
