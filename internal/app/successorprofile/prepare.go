package successorprofile

import (
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// Prepare binds the predecessor's admission contract for normal turns.
// An interactive turn with a prior session builds the current profile.
func Prepare(catalog commonprovider.Catalog, predecessorMeta metarecord.MetaRecord) providercandidate.PrepareCandidate {
	return func(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
		if request.RequestedConfig.Interactive && request.PriorSession != nil {
			return catalog.Candidate(request, environment)
		}
		return catalog.SuccessorCandidate(request, predecessorMeta, environment)
	}
}
