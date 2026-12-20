package ccrfixture

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// Recorded extends the static CCR substitution to the runner's
// preflight. That preflight re-runs the substitution's runtime-only probe,
// which observes the version and launch help but not the native launch-help
// projection a supervised inspection would record, so the registration's own
// Finalize is given the same recorded route projection the admission used.
// Facts that already carry a native projection pass through unchanged.
func Recorded(t *testing.T) commonprovider.Catalog {
	t.Helper()
	registration, err := Catalog(t, true).Lookup(ccrcontract.Provider)
	if err != nil {
		t.Fatal(err)
	}
	registration.PrepareExisting = withRecordedCCRRoute(t, registration.PrepareExisting)
	if registration.PrepareSuccessor != nil {
		registration.PrepareSuccessor = withRecordedCCRRoute(t, registration.PrepareSuccessor)
	}
	catalog, err := commonprovider.NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func withRecordedCCRRoute(t *testing.T, prepare providercandidate.PrepareExistingCandidate) providercandidate.PrepareExistingCandidate {
	t.Helper()
	route, err := controlrecord.MarshalCanonical(map[string]bool{"resume_route": true})
	if err != nil {
		t.Fatal(err)
	}
	return func(request taskspec.TaskRecord, meta metarecord.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
		candidate, err := prepare(request, meta, environment)
		if err != nil {
			return candidate, err
		}
		finalize := candidate.Finalize
		candidate.Finalize = func(facts json.RawMessage, now time.Time) (providerprofile.PreparedProfile, error) {
			decoded, decodeErr := providerfacts.DecodeInspectionFacts(facts)
			if decodeErr != nil || decoded.Runtime == nil || decoded.Native != nil {
				return finalize(facts, now)
			}
			merged, encodeErr := providerfacts.EncodeInspectionFacts(*decoded.Runtime, route)
			if encodeErr != nil {
				return providerprofile.PreparedProfile{}, encodeErr
			}
			return finalize(merged, now)
		}
		return candidate, nil
	}
}
