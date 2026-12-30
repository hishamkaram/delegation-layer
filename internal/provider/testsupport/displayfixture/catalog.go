// Package displayfixture gives tests a provider whose output can be shown.
package displayfixture

import (
	"errors"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/provider"
	"github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/display"
	"github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
	"github.com/hishamkaram/delegation-layer/internal/testutil/fakeprovider"
)

// Catalog has the fixture provider with the given converter, which may be nil.
// It can only show saved tasks; it prepares none.
func Catalog(t testing.TB, converter func(taskspec.TaskRecord) display.Converter) provider.Catalog {
	t.Helper()
	catalog, err := provider.NewCatalog(provider.Registration{
		Description: providercontract.Description{
			ID: fakeprovider.Provider, SupportedModes: []string{fakeprovider.Mode},
			SupportedOptions: []string{providercontract.OptionContinuation}, Continuation: providercontract.ContinuationNative,
			ReadOnly:     providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
			Runtime:      providercontract.RuntimeCapability{RequiredFlags: []string{"--fixture"}},
			Discoverable: true,
		},
		Prepare: candidate.ReadyCandidate(func(taskspec.TaskRecord) (profile.PreparedProfile, error) {
			return profile.PreparedProfile{}, errors.New("this fixture prepares nothing")
		}),
		Interpreters: []predicate.Interpreter{predicate.FixtureV1()},
		Display:      converter,
	})
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}
