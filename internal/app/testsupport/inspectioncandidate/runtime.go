package inspectioncandidate

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func Runtime(t *testing.T, request taskspec.TaskRecord, name, requiredFlag string) providercandidate.ProfileCandidate {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	digest := taskdigest.ComputeSHA256([]byte(path))
	definition, err := providerinspection.NewRuntimeInspectionDefinition(providercli.CLIInfo{Path: path, SHA256: digest}, request.CanonicalCwd, []string{"LANG=C"}, providercontract.RuntimeCapability{
		HelpArgs:      []string{"--help"},
		RequiredFlags: []string{requiredFlag},
	})
	if err != nil {
		t.Fatal(err)
	}
	return providercandidate.ProfileCandidate{
		Directory:  request.CanonicalCwd,
		Inspection: &definition,
		Finalize: func(json.RawMessage, time.Time) (providerprofile.PreparedProfile, error) {
			return Profile(request, request.CanonicalCwd, nil), nil
		},
	}
}

func Profile(req taskspec.TaskRecord, directory string, writableRoots []string) providerprofile.PreparedProfile {
	return providerprofile.PreparedProfile{
		Plan: execution.Plan{
			Executable: "/usr/bin/true",
			Directory:  directory,
			Predicate:  predicateref.FixturePredicateRef(),
		},
		ObservedVersion: "fixture-v2",
		Effective: effectivepolicy.EffectiveConfig{
			Containment: "fixture-only",
			Approval:    "never",
			Digest:      taskdigest.ComputeSHA256([]byte("inspection-profile")),
		},
		WritableRoots: writableRoots,
	}
}

func Invalid(request taskspec.TaskRecord, directory string, writableRoots []string, definition *providerinspection.InspectionDefinition) providercandidate.ProfileCandidate {
	return providercandidate.ProfileCandidate{
		Directory:     directory,
		WritableRoots: writableRoots,
		Inspection:    definition,
		Finalize: func(json.RawMessage, time.Time) (providerprofile.PreparedProfile, error) {
			return Profile(request, directory, writableRoots), nil
		},
	}
}
