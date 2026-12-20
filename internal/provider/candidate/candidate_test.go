package candidate_test

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	"github.com/hishamkaram/delegation-layer/internal/provider/internal/profilefixture"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func TestReadyCandidatePreservesProfileAndRefusesInspectionFacts(t *testing.T) {
	request := profilefixture.Request()
	profile := providerprofile.PreparedProfile{
		Plan: profilefixture.ArtifactPlan(request), ObservedVersion: "provider-1",
		Effective: effectivepolicy.EffectiveConfig{Containment: "read-only", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("config"))},
	}
	calls := 0
	candidate, err := providercandidate.ReadyCandidate(func(taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
		calls++
		return profile, nil
	})(request, profilefixture.Environment())
	if err != nil {
		t.Fatal(err)
	}
	if candidate.Inspection != nil {
		t.Fatal("ready provider unexpectedly requested a native inspection")
	}
	prepared, err := candidate.Finalize(nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if prepared.Plan.Executable != profile.Plan.Executable || !effectivepolicy.CompareEffectiveConfigs(prepared.Effective, profile.Effective) || calls != 1 {
		t.Fatal("finalization changed policy or reran preparation")
	}
	for _, facts := range []json.RawMessage{json.RawMessage(`{}`), json.RawMessage(`null`)} {
		if _, err = candidate.Finalize(facts, time.Now()); !errors.Is(err, providercontract.ErrProfileUnavailable) {
			t.Fatalf("unexpected facts accepted: %v", err)
		}
	}
}

func TestReadyCandidatePreservesPreparationRefusal(t *testing.T) {
	want := errors.New("static policy unavailable")
	candidate, err := providercandidate.ReadyCandidate(func(taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
		return providerprofile.PreparedProfile{}, want
	})(profilefixture.Request(), profilefixture.Environment())
	if !errors.Is(err, want) || candidate.Finalize != nil {
		t.Fatalf("refused preparation acquired a finalizer: %v", err)
	}
	if _, err = providercandidate.ReadyCandidate(nil)(profilefixture.Request(), profilefixture.Environment()); !errors.Is(err, providercontract.ErrProfileUnavailable) {
		t.Fatalf("nil factory accepted: %v", err)
	}
}

func TestCandidateRejectsWritableStateBeforeInspection(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	candidate := providercandidate.ProfileCandidate{
		Directory:     filepath.Join(base, "workspace"),
		WritableRoots: []string{filepath.Join(base, "native-cache")},
		Inspection: &providerinspection.InspectionDefinition{Project: func([]byte) (json.RawMessage, error) {
			t.Fatal("static placement invoked native projection")
			return nil, nil
		}},
	}
	if err = candidate.ValidateStatePlacement(filepath.Join(base, "native-cache", "state")); !errors.Is(err, providercontract.ErrProfileUnavailable) {
		t.Fatalf("provider-writable state accepted: %v", err)
	}
	if err = candidate.ValidateStatePlacement(filepath.Join(base, "state")); err != nil {
		t.Fatalf("isolated state refused: %v", err)
	}
}

func TestReadyCandidateIsolatesFactoryAndFinalizationStorage(t *testing.T) {
	request := profilefixture.Request()
	profile := providerprofile.PreparedProfile{
		Plan: profilefixture.ArtifactPlan(request), ObservedVersion: "provider-1",
		WritableRoots: []string{"/native-cache"},
		Effective: effectivepolicy.EffectiveConfig{
			Containment: "read-only", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("config")),
			Policy: &effectivepolicy.PolicyDetails{
				ProfileRevision: "profile-v1", RuntimeSHA256: taskdigest.ComputeSHA256([]byte("runtime")),
				Workspace: request.CanonicalCwd, WritableRoots: []string{"/native-cache"},
				Sources: []effectivepolicy.PolicySourceDigest{{Path: "/settings.json", Kind: "settings"}},
			},
		},
	}
	profile.Plan.Environment = []string{"LANG=C"}
	candidate, err := providercandidate.ReadyCandidate(func(taskspec.TaskRecord) (providerprofile.PreparedProfile, error) { return profile, nil })(request, profilefixture.Environment())
	if err != nil {
		t.Fatal(err)
	}
	want, err := candidate.Finalize(nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	mutate := func(p *providerprofile.PreparedProfile) {
		p.Plan.Arguments[0] = "changed"
		p.Plan.Environment[0] = "changed"
		p.Plan.InputFiles[0].Content = "changed"
		p.Plan.OutputArtifacts[0].Name = "changed"
		p.WritableRoots[0] = "/changed"
		p.Effective.Policy.ProfileRevision = "changed"
		p.Effective.Policy.WritableRoots[0] = "/changed"
		p.Effective.Policy.Sources[0].Kind = "changed"
	}
	mutate(&profile)
	got, err := candidate.Finalize(nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("factory mutation changed captured profile")
	}
	if candidate.WritableRoots[0] != "/native-cache" {
		t.Fatal("factory mutation changed placement policy")
	}
	mutate(&got)
	candidate.WritableRoots[0] = "/candidate-mutation"
	again, err := candidate.Finalize(nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, want) {
		t.Fatal("result or placement mutation changed later finalization")
	}
}
