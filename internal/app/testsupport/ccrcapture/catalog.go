package ccrcapture

import (
	"testing"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	"github.com/hishamkaram/delegation-layer/internal/provider/ccr"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func Catalog(t *testing.T, captured *providercandidate.ProfileCandidate) commonprovider.Catalog {
	t.Helper()
	registration := ccr.Registration()
	capture := func(prepare providercandidate.PrepareExistingCandidate) providercandidate.PrepareExistingCandidate {
		return func(request taskspec.TaskRecord, meta metarecord.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
			candidate, err := prepare(request, meta, environment)
			if err == nil {
				*captured = candidate
			}
			return candidate, err
		}
	}
	// A normal continuation prepares through the successor hook; reconstruction
	// of an admitted task prepares through the existing hook.
	registration.PrepareExisting = capture(registration.PrepareExisting)
	registration.PrepareSuccessor = capture(registration.PrepareSuccessor)
	catalog, err := commonprovider.NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}
