package profile

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/launchstamp"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskrequest "github.com/hishamkaram/delegation-layer/internal/task/request"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// TestFactsForCurrentRuntimeKeepsHistoricalVersionOutOfCurrentObservation
// projects saved admission facts onto the current installed executable. The
// saved proof stays byte-identical, and its old version is not reported as an
// observation of the executable that now launches.
func TestFactsForCurrentRuntimeKeepsHistoricalVersionOutOfCurrentObservation(t *testing.T) {
	stored, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{
		Executable: "/opt/provider/old/provider", Version: "provider-1", SHA256: strings.Repeat("a", 64),
	}, json.RawMessage(`{"eligible":true}`))
	if err != nil {
		t.Fatal(err)
	}
	original := string(stored)
	definition := providerinspection.InspectionDefinition{Runtime: &providerinspection.RuntimeProbeDefinition{Executable: "/opt/provider/next/provider"}}
	projected, err := factsForCurrentRuntime(providercandidate.ProfileCandidate{Inspection: &definition}, stored)
	if err != nil {
		t.Fatal(err)
	}
	if string(stored) != original {
		t.Fatal("saved admission proof was rewritten")
	}
	facts, err := providerfacts.DecodeInspectionFacts(projected)
	if err != nil {
		t.Fatal(err)
	}
	if *facts.Runtime != (providerfacts.RuntimeFacts{Executable: "/opt/provider/next/provider"}) || string(facts.Native) != `{"eligible":true}` {
		t.Fatalf("projected facts = %+v native=%s, want the current path only and the unchanged native projection", facts.Runtime, facts.Native)
	}
}

// TestFinalizeCandidateRecordsPathOnlyProviderRuntime proves a completed
// runtime preflight that observed only the installed path finalizes into a
// nonempty ProviderRuntime with no invented version or digest.
func TestFinalizeCandidateRecordsPathOnlyProviderRuntime(t *testing.T) {
	request := taskspec.TaskRecord{
		Provider: "alpha:print", Mode: "read-only", CanonicalCwd: "/workspace",
		RequestedConfig: taskrequest.TaskConfig{Permission: "read-only", Budget: "1s"}, BudgetNanos: int64(time.Second),
	}
	definition := providerinspection.InspectionDefinition{Runtime: &providerinspection.RuntimeProbeDefinition{Executable: "/opt/provider/provider"}}
	candidate := providercandidate.ProfileCandidate{
		Directory: request.CanonicalCwd, Inspection: &definition,
		Finalize: func(json.RawMessage, time.Time) (providerprofile.PreparedProfile, error) {
			profile := providerprofile.PreparedProfile{
				Effective: effectivepolicy.EffectiveConfig{Containment: "read-only", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("config"))},
			}
			profile.Plan.Executable, profile.Plan.Arguments, profile.Plan.Directory = "/opt/provider/provider", []string{"-"}, request.CanonicalCwd
			profile.Plan.Predicate = predicateref.PredicateRef{Adapter: request.Provider, Mode: request.Mode, Version: "1", SHA256: taskdigest.ComputeSHA256([]byte("predicate"))}
			return profile, nil
		},
	}
	facts, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{Executable: "/opt/provider/provider"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	profile, err := FinalizeCandidate(candidate, request, facts)
	if err != nil {
		t.Fatalf("path-only runtime observation was refused: %v", err)
	}
	if profile.Plan.ProviderRuntime != (launchstamp.ProviderRuntimeIdentity{Executable: "/opt/provider/provider"}) || profile.ObservedVersion != "" {
		t.Fatalf("provider runtime = %+v version=%q, want the installed path only", profile.Plan.ProviderRuntime, profile.ObservedVersion)
	}
}

// TestFinalizeSavedFactsAcceptsJournalReusedAcrossProviderUpdate reuses a
// completed journal whose facts name the provider observed before an update.
// Adapter finalizers bind facts to the current executable, so finalizing the
// raw saved facts refuses; the canonical saved-facts step projects them first.
func TestFinalizeSavedFactsAcceptsJournalReusedAcrossProviderUpdate(t *testing.T) {
	const current = "/opt/provider/next/provider"
	request := taskspec.TaskRecord{
		Provider: "alpha:print", Mode: "read-only", CanonicalCwd: "/workspace",
		RequestedConfig: taskrequest.TaskConfig{Permission: "read-only", Budget: "1s"}, BudgetNanos: int64(time.Second),
	}
	definition := providerinspection.InspectionDefinition{Runtime: &providerinspection.RuntimeProbeDefinition{Executable: current}}
	candidate := providercandidate.ProfileCandidate{
		Directory: request.CanonicalCwd, Inspection: &definition,
		Finalize: func(data json.RawMessage, _ time.Time) (providerprofile.PreparedProfile, error) {
			facts, err := providerfacts.DecodeInspectionFacts(data)
			if err != nil || facts.Runtime == nil || facts.Runtime.Executable != current || facts.Runtime.SHA256 != "" {
				return providerprofile.PreparedProfile{}, providercontract.ErrProfileUnavailable
			}
			profile := providerprofile.PreparedProfile{
				ObservedVersion: facts.Runtime.Version,
				Effective:       effectivepolicy.EffectiveConfig{Containment: "read-only", Approval: "never", Digest: taskdigest.ComputeSHA256([]byte("config"))},
			}
			profile.Plan.Executable, profile.Plan.Arguments, profile.Plan.Directory = current, []string{"-"}, request.CanonicalCwd
			profile.Plan.Predicate = predicateref.PredicateRef{Adapter: request.Provider, Mode: request.Mode, Version: "1", SHA256: taskdigest.ComputeSHA256([]byte("predicate"))}
			return profile, nil
		},
	}
	saved, err := providerfacts.EncodeInspectionFacts(providerfacts.RuntimeFacts{
		Executable: "/opt/provider/old/provider", Version: "provider-1", SHA256: strings.Repeat("a", 64),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = FinalizeCandidate(candidate, request, saved); err == nil {
		t.Fatal("fixture finalizer accepted facts for a different executable")
	}
	profile, err := FinalizeSavedFacts(candidate, request, saved)
	if err != nil {
		t.Fatalf("reused journal was refused after a provider-only update: %v", err)
	}
	if profile.Plan.ProviderRuntime != (launchstamp.ProviderRuntimeIdentity{Executable: current}) {
		t.Fatalf("provider runtime = %+v, want the current path without the historical version or digest", profile.Plan.ProviderRuntime)
	}
}
