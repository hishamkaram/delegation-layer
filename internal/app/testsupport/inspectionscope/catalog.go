package inspectionscope

import (
	"slices"
	"testing"

	admissionprofilefixture "github.com/hishamkaram/delegation-layer/internal/admission/testsupport/profilefixture"
	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// RecordingCatalog returns a discoverable fixture catalog whose
// preparation records the launch scope it receives and then refuses.
func RecordingCatalog(t *testing.T, receipts *[][]string) commonprovider.Catalog {
	t.Helper()
	interpreter, err := predicate.Default().Resolve(predicateref.FixturePredicateRef())
	admissionprofilefixture.RequireAppTest(t, err)
	catalog, err := commonprovider.NewCatalog(commonprovider.Registration{
		Description: providercontract.Description{
			ID:             config.ProviderFixture,
			SupportedModes: []string{config.ModeReadOnly},
			ReadOnly:       providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
			Discoverable:   true,
			Runtime:        providercontract.RuntimeCapability{RequiredFlags: []string{"--dispatch-only"}},
		},
		Interpreters: []predicate.Interpreter{interpreter},
		Prepare: func(_ taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
			*receipts = append(*receipts, slices.Clone(environment))
			return providercandidate.ProfileCandidate{}, providercontract.ErrAuthenticationBlocked
		},
		Models: func() providermodels.ModelDiscoveryDefinition { return providermodels.ModelDiscoveryDefinition{} },
	})
	admissionprofilefixture.RequireAppTest(t, err)
	return catalog
}
