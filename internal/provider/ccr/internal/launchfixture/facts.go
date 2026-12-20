package launchfixture

import (
	"encoding/json"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/controlrecord"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	ccrroute "github.com/hishamkaram/delegation-layer/internal/provider/ccr/route"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
)

func RouteFacts(t *testing.T, candidate providercandidate.ProfileCandidate, resumeRoute bool) json.RawMessage {
	t.Helper()
	if candidate.Inspection == nil {
		t.Fatal("candidate has no inspection")
	}
	native, err := controlrecord.MarshalCanonical(ccrroute.Capabilities{ResumeRoute: resumeRoute})
	if err != nil {
		t.Fatal(err)
	}
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{
		Executable: candidate.Inspection.Executable,
		SHA256:     candidate.Inspection.ExecutableSHA256,
	}, native)
	if err != nil {
		t.Fatal(err)
	}
	return facts
}

func LegacyFacts(t *testing.T, candidate providercandidate.ProfileCandidate) json.RawMessage {
	t.Helper()
	if candidate.Inspection == nil {
		t.Fatal("candidate has no inspection")
	}
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{
		Executable: candidate.Inspection.Executable,
		SHA256:     candidate.Inspection.ExecutableSHA256,
	}, json.RawMessage(`{"forwarded_flags_verified":true}`))
	if err != nil {
		t.Fatal(err)
	}
	return facts
}
