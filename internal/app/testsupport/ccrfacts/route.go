package ccrfacts

import (
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
)

func Encode(t *testing.T, candidate providercandidate.ProfileCandidate, route bool) []byte {
	t.Helper()
	native, err := controlrecord.MarshalCanonical(map[string]bool{"resume_route": route})
	if err != nil {
		t.Fatal(err)
	}
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{
		Executable: candidate.Inspection.Executable, SHA256: candidate.Inspection.ExecutableSHA256, Version: "fixture",
	}, native)
	if err != nil {
		t.Fatal(err)
	}
	return facts
}
