package catalog

import (
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider/evaluation"
)

func Registry() predicate.Registry {
	fixtureInterpreter, err := predicate.Default().Resolve(predicateref.FixturePredicateRef())
	if err != nil {
		panic(err)
	}
	registry, err := predicate.New(fixtureInterpreter, evaluation.Predicate())
	if err != nil {
		panic(err)
	}
	return registry
}

func Build(prepare providerprofile.PrepareProfile) commonprovider.Catalog {
	catalog, err := commonprovider.NewCatalog(commonprovider.Registration{
		Description: providercontract.Description{
			ID:               fakeprovider.Provider,
			SupportedModes:   []string{fakeprovider.Mode},
			SupportedOptions: []string{providercontract.OptionContinuation},
			Continuation:     providercontract.ContinuationNative,
			ReadOnly: providercontract.ReadOnlyCapability{
				Supported:   true,
				Mechanism:   providercontract.ReadOnlyNativePlan,
				Containment: providercontract.ReadOnlyProviderOwned,
			},
			Runtime:      providercontract.RuntimeCapability{RequiredFlags: []string{"--fixture"}},
			Discoverable: true,
		},
		Prepare:      providercandidate.ReadyCandidate(prepare),
		Interpreters: []predicate.Interpreter{evaluation.Predicate()},
	})
	if err != nil {
		panic(err)
	}
	return catalog
}
