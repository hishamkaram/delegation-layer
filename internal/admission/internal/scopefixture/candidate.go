package scopefixture

import (
	"encoding/json"
	"time"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// scopeInspectionCandidate declares a nonempty provider control environment,
// so admission merges it into the supervisor control environment.
func Candidate(request taskspec.TaskRecord) providercandidate.ProfileCandidate {
	workspace := request.CanonicalCwd
	digest := taskdigest.ComputeSHA256([]byte("fake"))
	environment := []string{"PROVIDER_PROFILE=fixture"}
	definition := providerinspection.InspectionDefinition{
		Revision: providercontract.RuntimeInspectionRevision, Executable: "/fake/provider", ExecutableSHA256: digest,
		Directory: workspace, Environment: environment, OutputLimit: providerinspection.MaxInspectionOutput,
		Runtime: &providerinspection.RuntimeProbeDefinition{Executable: "/fake/provider", ExecutableSHA256: digest, Directory: workspace, Environment: environment, RequiredFlags: []string{"--fixture"}},
	}
	return providercandidate.ProfileCandidate{Directory: workspace, Inspection: &definition, Finalize: func(json.RawMessage, time.Time) (providerprofile.PreparedProfile, error) {
		return providerprofile.PreparedProfile{}, providercontract.ErrProfileUnavailable
	}}
}
