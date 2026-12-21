package contract

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/hishamkaram/delegation-layer/internal/scheduler/contract/internal/testsupport/selectionfixture"
	schedulerequest "github.com/hishamkaram/delegation-layer/internal/scheduler/contract/request"
)

func TestTeamRequestNoTargetRetainsLegacyBytesAndDigest(t *testing.T) {
	// Frozen pre-Team request bytes and the existing independent definition
	// digest pin compatibility without deriving expectations from new output.
	const legacy = `{"provider":"codex:exec","canonical_cwd":"/work/repository","config":{"model":"gpt","permission":"read-only","review_target":{"kind":"base","value":"main"}}}` + "\n"
	encoded, err := schedulerequest.MarshalRequest(selectionfixture.Legacy())
	if err != nil || !bytes.Equal(encoded, []byte(legacy)) {
		t.Fatalf("legacy request = %q, %v; want %q", encoded, err, legacy)
	}
	decoded, err := schedulerequest.DecodeRequest([]byte(legacy))
	if err != nil || !schedulerequest.Equal(decoded, selectionfixture.Legacy()) || decoded.Team != nil {
		t.Fatalf("legacy decode = %+v, %v", decoded, err)
	}
	for _, definition := range []Definition{testDefinition(), testDefinition().Clone()} {
		digests, err := DefinitionDigests(definition)
		if err != nil || digests.DefinitionSHA256 != goldenDefinitionSHA256 {
			t.Fatalf("legacy definition digest = %+v, %v; want %s", digests, err, goldenDefinitionSHA256)
		}
	}
}

func TestTeamRequestCloneOwnsTargetProjectAndOptions(t *testing.T) {
	original := selectionfixture.Team()
	clone := original.Clone()
	if !reflect.DeepEqual(original, clone) || !schedulerequest.Equal(original, clone) {
		t.Fatal("equal cloned values were compared by pointer identity")
	}
	clone.Team.MemberID = "secondary"
	clone.Team.Team.Project.Path = "/work/another/.git"
	clone.Config.ReviewTarget.Value = "branch"
	if !reflect.DeepEqual(original, selectionfixture.Team()) || schedulerequest.Equal(original, clone) {
		t.Fatal("clone aliases the original or target changes compare equal")
	}
	definition := testDefinition()
	definition.Request = selectionfixture.Team()
	copy := definition.Clone()
	copy.Request.Team.CatalogID = "fedcba9876543210fedcba9876543210"
	copy.Request.Team.Team.Project.Kind = "directory"
	if !reflect.DeepEqual(definition.Request, selectionfixture.Team()) {
		t.Fatal("Definition.Clone shares Team target memory")
	}
}

func TestTeamRequestEqualityAndDigestBindRequestedTarget(t *testing.T) {
	changes := []struct {
		name string
		edit func(*schedulerequest.Request)
	}{
		{"team", func(r *schedulerequest.Request) { r.Team.Team.TeamID = "other-team" }},
		{"member", func(r *schedulerequest.Request) { r.Team.MemberID = "secondary" }},
		{"catalog", func(r *schedulerequest.Request) { r.Team.CatalogID = "fedcba9876543210fedcba9876543210" }},
		{"project", func(r *schedulerequest.Request) { r.Team.Team.Project.Path = "/work/another/.git" }},
		{"scope", func(r *schedulerequest.Request) { r.Team.Team.Scope, r.Team.Team.Project = "user", nil }},
		{"provider", func(r *schedulerequest.Request) { r.Provider = "future-agent:exec" }},
		{"auto", func(r *schedulerequest.Request) { r.Auto = true }},
		{"model", func(r *schedulerequest.Request) { r.Config.Model = "other/exact-model" }},
		{"effort", func(r *schedulerequest.Request) { r.Config.Effort = "experimental" }},
	}
	original := testDefinition()
	original.Request = selectionfixture.Team()
	before, err := DefinitionDigests(original)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range changes {
		t.Run(change.name, func(t *testing.T) {
			changed := original.Clone()
			change.edit(&changed.Request)
			after, err := DefinitionDigests(changed)
			if err != nil || after.DefinitionSHA256 == before.DefinitionSHA256 || schedulerequest.Equal(original.Request, changed.Request) {
				t.Fatalf("changed requested identity compared equal: %+v, %v", after, err)
			}
		})
	}
}
