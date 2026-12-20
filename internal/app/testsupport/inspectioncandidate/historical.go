package inspectioncandidate

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func HistoricalCatalog(
	t *testing.T,
	workspace string,
	prepareCalls, existingCalls *int,
) commonprovider.Catalog {
	t.Helper()
	ref := predicateref.FixturePredicateRef()
	interpreter, err := predicate.Default().Resolve(ref)
	if err != nil {
		t.Fatal(err)
	}
	profileCandidate := func(version string) providercandidate.ProfileCandidate {
		return HistoricalProfile(workspace, ref, version)
	}
	catalog, err := commonprovider.NewCatalog(commonprovider.Registration{
		Description: providercontract.Description{
			ID:             config.ProviderFixture,
			SupportedModes: []string{config.ModeReadOnly},
			ReadOnly:       providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
			Runtime:        providercontract.RuntimeCapability{RequiredFlags: []string{"--fixture"}},
			Discoverable:   true,
		},
		Prepare: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
			(*prepareCalls)++
			return profileCandidate("portable"), nil
		},
		PrepareExisting: func(taskspec.TaskRecord, metarecord.MetaRecord, []string) (providercandidate.ProfileCandidate, error) {
			(*existingCalls)++
			return profileCandidate("legacy"), nil
		},
		Interpreters: []predicate.Interpreter{interpreter},
	})
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func HistoricalProfile(
	workspace string,
	ref predicateref.PredicateRef,
	version string,
) providercandidate.ProfileCandidate {
	profile := providerprofile.PreparedProfile{
		Plan: execution.Plan{
			Executable: "/usr/bin/true",
			Directory:  workspace,
			Predicate:  ref,
		},
		ObservedVersion: version,
		Effective: effectivepolicy.EffectiveConfig{
			Containment: config.ModeReadOnly,
			Approval:    "never",
			Digest:      taskdigest.ComputeSHA256([]byte(version)),
		},
	}
	return providercandidate.ProfileCandidate{
		Directory: workspace,
		Finalize: func(json.RawMessage, time.Time) (providerprofile.PreparedProfile, error) {
			return profile, nil
		},
	}
}
