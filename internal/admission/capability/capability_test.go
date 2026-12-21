package capability

import (
	"errors"
	"testing"

	admissionfailure "github.com/hishamkaram/delegation-layer/internal/admission/failure"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestRuntimeCapabilityEvidenceDoesNotAliasDefinition(t *testing.T) {
	candidate := providercandidate.ProfileCandidate{Inspection: &providerinspection.InspectionDefinition{
		Runtime: &providerinspection.RuntimeProbeDefinition{
			HelpArgs: []string{"--help"}, RequiredFlags: []string{"--json"},
		},
	}}
	evidence := RuntimeCapabilityFor(candidate, providerprofile.PreparedProfile{ObservedVersion: "observed-version"})
	if evidence == nil {
		t.Fatal("runtime evidence was omitted")
	}
	candidate.Inspection.Runtime.HelpArgs[0] = "changed-argument"
	candidate.Inspection.Runtime.RequiredFlags[0] = "changed-flag"
	if evidence.HelpArgs[0] != "--help" || evidence.RequiredFlags[0] != "--json" {
		t.Fatalf("runtime definition mutated detached evidence: %+v", evidence)
	}
	evidence.HelpArgs[0] = "projection-argument"
	evidence.RequiredFlags[0] = "projection-flag"
	if candidate.Inspection.Runtime.HelpArgs[0] != "changed-argument" || candidate.Inspection.Runtime.RequiredFlags[0] != "changed-flag" {
		t.Fatal("evidence projection mutated the provider definition")
	}
}

func TestCapabilityEvidenceRequiresDescriptionReader(t *testing.T) {
	_, err := Observe(nil, taskspec.TaskRecord{}, providercandidate.ProfileCandidate{}, providerprofile.PreparedProfile{})
	var staged *admissionfailure.StageError
	if !errors.Is(err, task.ErrEvidenceFault) || !errors.As(err, &staged) || staged.Stage() != "select-provider" {
		t.Fatalf("missing description reader did not fail at its observation boundary: %v", err)
	}
}
