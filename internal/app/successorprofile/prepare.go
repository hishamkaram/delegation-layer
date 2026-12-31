package successorprofile

import (
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// Prepare binds the predecessor's admission contract. The provider decides
// which profile its new turn takes.
func Prepare(catalog commonprovider.Catalog, predecessorMeta metarecord.MetaRecord) providercandidate.PrepareCandidate {
	return func(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
		return catalog.SuccessorCandidate(request, predecessorMeta, environment)
	}
}
