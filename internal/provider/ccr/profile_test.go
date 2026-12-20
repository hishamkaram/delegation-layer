package ccr

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	commonprovider "github.com/hishamkaram/delegation-layer/internal/provider"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	"github.com/hishamkaram/delegation-layer/internal/provider/ccr/internal/launchfixture"
	"github.com/hishamkaram/delegation-layer/internal/provider/ccr/internal/requestfixture"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestCatalogRequiresAliasAndCopiesMetadata(t *testing.T) {
	catalog, err := commonprovider.NewCatalog(Registration())
	if err != nil {
		t.Fatal(err)
	}
	request := requestfixture.Request()
	request.RequestedConfig.Model = ""
	if err := catalog.ValidateRequest(request); !errors.Is(err, providerpermission.ErrUnsupportedOption) || !strings.Contains(err.Error(), "--model") {
		t.Fatalf("missing alias: %v", err)
	}
	description := catalog.Descriptions()[0]
	description.RequiredOptions[0] = "mutated"
	if catalog.Descriptions()[0].RequiredOptions[0] != providercontract.OptionModel {
		t.Fatal("required options escaped catalog ownership")
	}
	request.RequestedConfig.Model = "not-yet-discovered"
	if err := catalog.ValidateRequest(request); err != nil {
		t.Fatal(err)
	}
}

func TestFreshProfileSelectsRouteCompatiblePreparation(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "ccr"), []byte("fixture"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", directory)
	t.Setenv("PATH", directory)

	request := requestfixture.Request()
	request.CanonicalCwd = directory
	for name, resumeRoute := range map[string]bool{"legacy": false, "route-preserving": true} {
		t.Run(name, func(t *testing.T) {
			testFreshProfileRoute(t, request, resumeRoute)
		})
	}
}

func testFreshProfileRoute(t *testing.T, request taskspec.TaskRecord, resumeRoute bool) {
	t.Helper()
	candidate, err := PrepareCandidate(request, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	if candidate.Admit != nil {
		t.Fatal("CCR route inspection exposed static admission")
	}
	if candidate.Inspection == nil || !slices.Equal(candidate.Inspection.Arguments, []string{"launch", "--help"}) || slices.Contains(candidate.Inspection.Runtime.RequiredFlags, "--resume-route") {
		t.Fatalf("inspection=%+v", candidate.Inspection)
	}
	profile, err := candidate.Finalize(launchfixture.RouteFacts(t, candidate, resumeRoute), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	want := ccrcontract.ModeledReference(request.Mode)
	if resumeRoute {
		want = ccrcontract.Reference(request.Mode)
	}
	if !profile.Plan.Predicate.Equal(want) {
		t.Fatalf("predicate=%+v want=%+v", profile.Plan.Predicate, want)
	}
}
