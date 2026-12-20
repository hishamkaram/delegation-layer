package provider

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	"github.com/hishamkaram/delegation-layer/internal/provider/internal/profilefixture"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// mixedCatalogCandidate is a candidate with a native projection and a runtime
// probe whose refreshed-facts decision counts its calls.
func mixedCatalogCandidate(t *testing.T, request taskspec.TaskRecord, decisions *int) providercandidate.ProfileCandidate {
	t.Helper()
	definition, err := providerinspection.NewRuntimeInspectionDefinition(providercli.CLIInfo{Path: "/bin/provider", SHA256: strings.Repeat("a", 64)}, request.CanonicalCwd, []string{"LANG=C"},
		providercontract.RuntimeCapability{RequiredFlags: []string{"--provider-test"}})
	if err != nil {
		t.Fatal(err)
	}
	definition.Arguments = []string{"--native"}
	definition.Project = func([]byte) (json.RawMessage, error) { return json.RawMessage(`{"capable":true}`), nil }
	candidate, err := providercandidate.ReadyCandidate(func(request taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
		return profilefixture.Profile(profilefixture.Plan(request)), nil
	})(request, nil)
	if err != nil {
		t.Fatal(err)
	}
	candidate.Inspection = &definition
	candidate.AcceptRefreshedNativeFacts = func(json.RawMessage, json.RawMessage) error {
		*decisions++
		return nil
	}
	return candidate
}

// TestCatalogForwardsRefreshedNativeFactsDecision keeps the provider's
// decision through every catalog preparation operation and refuses it
// without a mixed native and runtime inspection.
func TestCatalogForwardsRefreshedNativeFactsDecision(t *testing.T) {
	decisions := 0
	shape := "mixed"
	registration := testRegistration("alpha:print", "read-only")
	prepare := func(request taskspec.TaskRecord, _ []string) (providercandidate.ProfileCandidate, error) {
		candidate := mixedCatalogCandidate(t, request, &decisions)
		switch shape {
		case "runtime only":
			candidate.Inspection.Arguments, candidate.Inspection.Project = nil, nil
		case "no runtime":
			candidate.Inspection.Runtime = nil
		case "no inspection":
			candidate.Inspection = nil
		}
		return candidate, nil
	}
	registration.Prepare = prepare
	registration.PrepareExisting = func(request taskspec.TaskRecord, _ taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
		return prepare(request, environment)
	}
	registration.PrepareSuccessor = registration.PrepareExisting
	catalog, err := NewCatalog(registration)
	if err != nil {
		t.Fatal(err)
	}
	request := catalogPreparationRequest()
	predecessor := taskmeta.MetaRecord{Predicate: predicateref.FixturePredicateRef()}
	operations := map[string]func() (providercandidate.ProfileCandidate, error){
		"fresh": func() (providercandidate.ProfileCandidate, error) {
			return catalog.Candidate(request, profilefixture.Environment())
		},
		"existing": func() (providercandidate.ProfileCandidate, error) {
			return catalog.ExistingCandidate(request, predecessor, profilefixture.Environment())
		},
		"successor": func() (providercandidate.ProfileCandidate, error) {
			return catalog.SuccessorCandidate(request, predecessor, profilefixture.Environment())
		},
	}
	for name, operation := range operations {
		shape = "mixed"
		candidate, candidateErr := operation()
		if candidateErr != nil || candidate.AcceptRefreshedNativeFacts == nil {
			t.Fatalf("%s lost the decision: %v", name, candidateErr)
		}
		before := decisions
		if decisionErr := candidate.AcceptRefreshedNativeFacts(json.RawMessage(`{}`), json.RawMessage(`{}`)); decisionErr != nil || decisions != before+1 {
			t.Fatalf("%s decision was not the provider's: %v", name, decisionErr)
		}
		for _, invalid := range []string{"runtime only", "no runtime", "no inspection"} {
			shape = invalid
			if _, candidateErr = operation(); !errors.Is(candidateErr, providercontract.ErrProfileUnavailable) {
				t.Errorf("%s accepted a decision with %s: %v", name, invalid, candidateErr)
			}
		}
	}
}
