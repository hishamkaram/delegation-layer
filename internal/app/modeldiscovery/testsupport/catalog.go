package testsupport

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// Catalog builds a discoverable fixture provider whose Prepare
// step is supplied by the test. workspace is the canonical provider directory.
func Catalog(t *testing.T, workspace string, prepareErr error) commonprovider.Catalog {
	t.Helper()
	interpreter, err := predicate.Default().Resolve(predicateref.FixturePredicateRef())
	if err != nil {
		t.Fatal(err)
	}
	inspection := providerinspection.InspectionDefinition{
		Revision: providercontract.RuntimeInspectionRevision, Executable: "/fake/provider", ExecutableSHA256: taskdigest.ComputeSHA256([]byte("fake")),
		Directory: workspace, Environment: []string{}, OutputLimit: providerinspection.MaxInspectionOutput,
		Runtime: &providerinspection.RuntimeProbeDefinition{Executable: "/fake/provider", ExecutableSHA256: taskdigest.ComputeSHA256([]byte("fake")), Directory: workspace, Environment: []string{}, RequiredFlags: []string{"--fixture"}},
	}
	catalog, err := commonprovider.NewCatalog(commonprovider.Registration{
		Description: providercontract.Description{
			ID:             config.ProviderFixture,
			SupportedModes: []string{config.ModeReadOnly},
			ReadOnly:       providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
			Discoverable:   true,
			Runtime:        providercontract.RuntimeCapability{RequiredFlags: []string{"--fixture"}},
		},
		Interpreters: []predicate.Interpreter{interpreter},
		Prepare: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
			if prepareErr != nil {
				return providercandidate.ProfileCandidate{}, prepareErr
			}
			return providercandidate.ProfileCandidate{Directory: workspace, Inspection: &inspection}, nil
		},
		Models: func() providermodels.ModelDiscoveryDefinition {
			return providermodels.ModelDiscoveryDefinition{Arguments: []string{"models"}, Source: "fixture", Project: func([]byte, []byte, []byte, bool) (providermodels.ModelCatalog, error) {
				t.Error("failure fixture reached provider projection")
				return providermodels.ModelCatalog{}, nil
			}}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func Arguments(root, cwd string) []string {
	return []string{"--root", root, "models", "--provider", config.ProviderFixture, "--cwd", cwd}
}
