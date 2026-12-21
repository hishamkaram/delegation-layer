package modelcandidate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providermodels "github.com/hishamkaram/delegation-layer/internal/provider/models"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestDiscoveryCandidateDoesNotRequireDispatchFlagsOrFinalize(t *testing.T) {
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	interpreter, err := predicate.Default().Resolve(predicateref.FixturePredicateRef())
	if err != nil {
		t.Fatal(err)
	}
	original := providerinspection.InspectionDefinition{
		Revision: providercontract.RuntimeInspectionRevision, Executable: "/fake/provider", ExecutableSHA256: taskdigest.ComputeSHA256([]byte("fake")),
		Directory: workspace, Environment: []string{}, OutputLimit: providerinspection.MaxInspectionOutput,
		Runtime: &providerinspection.RuntimeProbeDefinition{Executable: "/fake/provider", ExecutableSHA256: taskdigest.ComputeSHA256([]byte("fake")), Directory: workspace, Environment: []string{}, RequiredFlags: []string{"--dispatch-only"}},
	}
	registration := commonprovider.Registration{
		Description: providercontract.Description{
			ID:             config.ProviderFixture,
			SupportedModes: []string{config.ModeReadOnly},
			ReadOnly:       providercontract.ReadOnlyCapability{Supported: true, Mechanism: providercontract.ReadOnlyNativePlan, Containment: providercontract.ReadOnlyProviderOwned},
			Discoverable:   true,
			Runtime:        providercontract.RuntimeCapability{RequiredFlags: []string{"--dispatch-only"}},
		},
		Interpreters: []predicate.Interpreter{interpreter},
		Prepare: func(taskspec.TaskRecord, []string) (providercandidate.ProfileCandidate, error) {
			return providercandidate.ProfileCandidate{Directory: workspace, Inspection: &original, Finalize: func(json.RawMessage, time.Time) (providerprofile.PreparedProfile, error) {
				t.Fatal("discovery finalized a task")
				return providerprofile.PreparedProfile{}, nil
			}}, nil
		},
		Models: func() providermodels.ModelDiscoveryDefinition {
			return providermodels.ModelDiscoveryDefinition{Arguments: []string{"models"}, Source: "fixture", Project: func([]byte, []byte, []byte, bool) (providermodels.ModelCatalog, error) {
				t.Fatal("static discovery launched projection")
				return providermodels.ModelCatalog{}, nil
			}}
		},
	}
	catalog, err := commonprovider.NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := Prepare(catalog, os.Environ(), root, taskspec.TaskRecord{Provider: config.ProviderFixture, CanonicalCwd: workspace})
	if err != nil {
		t.Fatal(err)
	}
	if candidate.Inspection.Runtime != nil || candidate.Inspection.Models == nil || original.Runtime == nil || original.Models != nil {
		t.Fatal("discovery leaked dispatch checks or mutated its definition")
	}
}
