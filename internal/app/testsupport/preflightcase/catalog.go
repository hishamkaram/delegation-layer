package preflightcase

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
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

type Fixture struct {
	Root, Cwd                   string
	prepareCalls, finalizeCalls int
	PrepareFault, FinalizeFault error
}

func (fixture *Fixture) Candidate(request taskspec.TaskRecord, _ []string) (providercandidate.ProfileCandidate, error) {
	fixture.prepareCalls++
	if fixture.PrepareFault != nil {
		return providercandidate.ProfileCandidate{}, fixture.PrepareFault
	}
	return providercandidate.ProfileCandidate{Directory: request.CanonicalCwd, Finalize: func(json.RawMessage, time.Time) (providerprofile.PreparedProfile, error) {
		fixture.finalizeCalls++
		if fixture.FinalizeFault != nil {
			return providerprofile.PreparedProfile{}, fixture.FinalizeFault
		}
		ref := Predicate(request.Provider)
		return providerprofile.PreparedProfile{Plan: execution.Plan{Executable: "/fixture/provider", Directory: request.CanonicalCwd, Predicate: ref}, ObservedVersion: "fixture", Effective: effectivepolicy.EffectiveConfig{Containment: "fixture", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("fixture"))}}, nil
	}}, nil
}

func Predicate(id string) predicateref.PredicateRef {
	return predicateref.PredicateRef{Adapter: id, Mode: config.ModeReadOnly, Version: "1", SHA256: taskdigest.ComputeSHA256([]byte(id))}
}

func Catalog(t *testing.T, prepare providercandidate.PrepareCandidate) commonprovider.Catalog {
	t.Helper()
	const id = "fixture:preflight"
	catalog, err := commonprovider.NewCatalog(commonprovider.Registration{
		Description: providercontract.Description{ID: id, SupportedModes: []string{config.ModeReadOnly}, SupportedOptions: []string{providercontract.OptionContinuation}, Continuation: providercontract.ContinuationNative, ReadOnly: providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned}, Runtime: providercontract.RuntimeCapability{RequiredFlags: []string{"--fixture"}}, Discoverable: true},
		Prepare:     prepare, Interpreters: []predicate.Interpreter{Reject(Predicate(id))},
	})
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func (fixture *Fixture) Prepared() int  { return fixture.prepareCalls }
func (fixture *Fixture) Finalized() int { return fixture.finalizeCalls }
