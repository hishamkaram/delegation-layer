package candidate

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/predicate"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task/prooferr"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// Bind snapshots the candidate and binds both preparation paths to the registered predicates.
func Bind(request taskspec.TaskRecord, candidate ProfileCandidate, registry predicate.Registry) (ProfileCandidate, error) {
	if candidate.Directory != request.CanonicalCwd {
		return ProfileCandidate{}, taskfault.ErrIdentityMismatch
	}
	if candidate.Finalize == nil {
		return ProfileCandidate{}, fmt.Errorf("%w: missing candidate finalizer", providercontract.ErrProfileUnavailable)
	}
	if candidate.AcceptRefreshedNativeFacts != nil && (candidate.Inspection == nil || candidate.Inspection.Runtime == nil || candidate.Inspection.RuntimeOnly()) {
		return ProfileCandidate{}, fmt.Errorf("%w: a refreshed native facts decision requires a mixed native and runtime inspection", providercontract.ErrProfileUnavailable)
	}
	candidate.WritableRoots = slices.Clone(candidate.WritableRoots)
	if candidate.Inspection != nil {
		definition, _, snapshotErr := candidate.Inspection.Snapshot()
		if snapshotErr != nil {
			return ProfileCandidate{}, snapshotErr
		}
		candidate.Inspection = &definition
	}
	bindCatalogFinalizer(request, &candidate, registry)
	if err := bindCatalogAdmission(request, &candidate, registry); err != nil {
		return ProfileCandidate{}, err
	}
	return candidate, nil
}

func bindCatalogFinalizer(request taskspec.TaskRecord, candidate *ProfileCandidate, registry predicate.Registry) {
	source := *candidate
	candidate.Finalize = func(facts json.RawMessage, now time.Time) (providerprofile.PreparedProfile, error) {
		profile, finalizeErr := source.Finalize(facts, now)
		if finalizeErr != nil {
			return providerprofile.PreparedProfile{}, prooferr.WithClass(providercontract.ErrProfileUnavailable, finalizeErr)
		}
		if profile.Plan.Directory != source.Directory || !slices.Equal(profile.WritableRoots, source.WritableRoots) {
			return providerprofile.PreparedProfile{}, taskfault.ErrIdentityMismatch
		}
		if _, resolveErr := registry.Resolve(profile.Plan.Predicate); resolveErr != nil {
			return providerprofile.PreparedProfile{}, fmt.Errorf("%w: provider returned an unregistered predicate: %w", providercontract.ErrProfileUnavailable, resolveErr)
		}
		if runtimeErr := source.ValidateRuntimeProfile(profile); runtimeErr != nil {
			return providerprofile.PreparedProfile{}, runtimeErr
		}
		return normalizeCatalogProfile(request, profile, false)
	}
}

func bindCatalogAdmission(request taskspec.TaskRecord, candidate *ProfileCandidate, registry predicate.Registry) error {
	if candidate.Admit == nil {
		return nil
	}
	if candidate.Inspection == nil || !candidate.Inspection.RuntimeOnly() {
		return fmt.Errorf("%w: static admission requires runtime-only inspection", providercontract.ErrProfileUnavailable)
	}
	source := *candidate
	candidate.Admit = func() (providerprofile.PreparedProfile, error) {
		profile, admitErr := source.AdmissionProfile(request)
		if admitErr != nil {
			return providerprofile.PreparedProfile{}, prooferr.WithClass(providercontract.ErrProfileUnavailable, admitErr)
		}
		if _, resolveErr := registry.Resolve(profile.Plan.Predicate); resolveErr != nil {
			return providerprofile.PreparedProfile{}, fmt.Errorf("%w: provider returned an unregistered predicate: %w", providercontract.ErrProfileUnavailable, resolveErr)
		}
		return normalizeCatalogProfile(request, profile, true)
	}
	return nil
}
