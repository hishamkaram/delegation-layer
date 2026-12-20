package provider

import (
	"errors"
	"testing"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/internal/profilefixture"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task/launchfiles"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestCatalogNormalizesPreparedDeclarationsAndChecksWriterContract(t *testing.T) {
	request := profilefixture.Request()
	registration := testRegistration(request.Provider, request.Mode)
	registration.Prepare = providercandidate.ReadyCandidate(func(req taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
		plan := profilefixture.ArtifactPlan(req)
		plan.InputFiles = append(plan.InputFiles, launchfiles.InputFile{Name: "a.json", ArgumentIndex: 3, Content: "a"})
		return profilefixture.Profile(plan), nil
	})
	catalog, err := NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := catalog.Prepare(request, profilefixture.Environment())
	if err != nil {
		t.Fatal(err)
	}
	if len(prepared.Plan.InputFiles) != 2 || prepared.Plan.InputFiles[0].Name != "a.json" || prepared.Plan.InputFiles[1].Name != "settings.json" {
		t.Fatalf("prepared input declarations were not normalized: %+v", prepared.Plan.InputFiles)
	}
	if len(prepared.Plan.OutputArtifacts) != 1 || prepared.Plan.OutputArtifacts[0].Name != "answer.txt" {
		t.Fatalf("prepared output declarations changed: %+v", prepared.Plan.OutputArtifacts)
	}
	prepared.Plan.InputFiles[0].Content = "x"
	preparedAgain, err := catalog.Prepare(request, profilefixture.Environment())
	if err != nil {
		t.Fatal(err)
	}
	if preparedAgain.Plan.InputFiles[0].Content != "a" {
		t.Fatal("catalog returned shared input content")
	}

	registration.Prepare = providercandidate.ReadyCandidate(func(req taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
		plan := profilefixture.ArtifactPlan(req)
		plan.OutputWriterContract = "snapshot-only-v1"
		return profilefixture.Profile(plan), nil
	})
	catalog, catalogErr := NewCatalog(registration)
	if catalogErr != nil {
		t.Fatal(catalogErr)
	}
	if _, err = catalog.Prepare(request, profilefixture.Environment()); !errors.Is(err, providercontract.ErrProfileUnavailable) {
		t.Fatalf("unsupported writer contract was accepted: %v", err)
	}
}
