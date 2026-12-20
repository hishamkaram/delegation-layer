package profile

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task/launchstamp"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func FinalizeCandidate(candidate providercandidate.ProfileCandidate, req taskspec.TaskRecord, facts json.RawMessage) (providerprofile.PreparedProfile, error) {
	if candidate.Finalize == nil || (candidate.Inspection != nil && len(facts) == 0) {
		return providerprofile.PreparedProfile{}, providercontract.ErrProfileUnavailable
	}
	profile, err := candidate.Finalize(facts, time.Now())
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	if err = profile.Validate(req); err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	if err = candidate.ValidateRuntimeProfile(profile); err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	if profile.Plan.Directory != candidate.Directory || !slices.Equal(profile.WritableRoots, candidate.WritableRoots) {
		return providerprofile.PreparedProfile{}, providercontract.ErrProfileUnavailable
	}
	if candidate.Inspection != nil && candidate.Inspection.Runtime != nil {
		// The supervised runtime probe observed this installed executable. Its
		// version and digest are optional observations recorded only when present.
		profile.Plan.ProviderRuntime = launchstamp.ProviderRuntimeIdentity{
			Executable: profile.Plan.Executable,
			Version:    profile.ObservedVersion,
			SHA256:     profile.Plan.ExecutableSHA256,
		}
	}
	return profile, nil
}

// finalizeSavedFacts finalizes the current candidate from facts recorded by a
// completed inspection journal. A journal may be reused after a provider-only
// change, so its facts are first projected onto the current installed
// executable; the journal itself is never rewritten or rerun.
func FinalizeSavedFacts(candidate providercandidate.ProfileCandidate, req taskspec.TaskRecord, facts json.RawMessage) (providerprofile.PreparedProfile, error) {
	facts, err := factsForCurrentRuntime(candidate, facts)
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	return FinalizeCandidate(candidate, req, facts)
}

func finalizeMatchedProfile(candidate providercandidate.ProfileCandidate, facts json.RawMessage, root string, req taskspec.TaskRecord, meta taskmeta.MetaRecord) (providerprofile.PreparedProfile, error) {
	if meta.RuntimePreflightSHA256 != "" {
		profile, err := candidate.AdmissionProfile(req)
		if err != nil {
			return providerprofile.PreparedProfile{}, err
		}
		if err = profile.MatchesPendingRuntimeRefresh(req, meta); err != nil {
			return providerprofile.PreparedProfile{}, err
		}
		if err = profile.ValidateStatePlacement(root); err != nil {
			return providerprofile.PreparedProfile{}, err
		}
		return profile, nil
	}
	profile, err := FinalizeSavedFacts(candidate, req, facts)
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	if err = matchPreparedProfile(candidate, profile, req, meta); err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	if err = profile.ValidateStatePlacement(root); err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	return profile, nil
}

// prepareMatchedProfile refreshes the provider's compiled launch profile and
// checks it against the immutable admission record. Callers use it immediately
// before any fresh submission and again after supervisor reconciliation, so a
// policy or placement change cannot cross the next authority boundary.
func (profiles Profiles) Match(root string, req taskspec.TaskRecord, meta taskmeta.MetaRecord) (providerprofile.PreparedProfile, error) {
	return profiles.MatchContext(context.Background(), root, req, meta)
}

func (profiles Profiles) MatchContext(ctx context.Context, root string, req taskspec.TaskRecord, meta taskmeta.MetaRecord) (providerprofile.PreparedProfile, error) {
	candidate, facts, err := profiles.ExistingContext(ctx, root, req, meta)
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	return finalizeMatchedProfile(candidate, facts, root, req, meta)
}

func Initial(candidate providercandidate.ProfileCandidate, request taskspec.TaskRecord) (providerprofile.PreparedProfile, error) {
	if candidate.Inspection != nil {
		return providerprofile.PreparedProfile{}, nil
	}
	return FinalizeCandidate(candidate, request, nil)
}
