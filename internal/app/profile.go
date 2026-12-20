package app

import (
	"context"
	"os"

	"github.com/hishamkaram/delegation-layer/internal/app/profilechoice"
	"github.com/hishamkaram/delegation-layer/internal/app/successorprofile"

	admissionprofile "github.com/hishamkaram/delegation-layer/internal/admission/profile"
	"github.com/hishamkaram/delegation-layer/internal/app/inspectionpredecessor"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/taskdir"

	"github.com/hishamkaram/delegation-layer/internal/app/nativecatalog"

	"github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// Keep the historical app names as aliases for the common consumer contract.
// Existing acceptance fixtures can continue to inject profiles while the
// production path selects them from the explicit catalog.
type (
	PreparedProfile = providerprofile.PreparedProfile
	PrepareProfile  = providerprofile.PrepareProfile
)

// NativeProfile is the compatibility entry point for callers that need the
// production provider profile without constructing the app dependencies
// manually. As an entrypoint, it captures the caller's environment once.
func NativeProfile(request taskspec.TaskRecord) (PreparedProfile, error) {
	return nativecatalog.New().Prepare(request, os.Environ())
}

type admissionCandidateSource struct{ dependencies Dependencies }

func (source admissionCandidateSource) Current(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	return source.dependencies.normalized().PrepareCandidate(request, environment)
}

func (source admissionCandidateSource) ForTask(request taskspec.TaskRecord, meta *metarecord.MetaRecord, environment []string) (providercandidate.ProfileCandidate, bool, error) {
	normalized := source.dependencies.normalized()
	if !profilechoice.Existing(request, meta, normalized.Catalog, normalized.useCatalogExisting, normalized.PrepareProfile != nil) {
		candidate, err := normalized.normalized().PrepareCandidate(request, environment)
		return candidate, false, err
	}
	candidate, err := normalized.Catalog.ExistingCandidate(request, *meta, environment)
	return candidate, true, err
}

// admissionProfiles binds the composition's captured launch scope.
func admissionProfiles(deps Dependencies) admissionprofile.Profiles {
	return profilesForEnvironment(deps, deps.Environment)
}

func profilesForEnvironment(deps Dependencies, environment []string) admissionprofile.Profiles {
	return admissionprofile.NewProfiles(admissionCandidateSource{dependencies: deps}, func(ctx context.Context, root string) (*taskdir.Store, error) {
		return taskdir.OpenStoreWithPredicatesContext(ctx, root, deps.normalized().storeDependencies().registry())
	}, environment)
}

// scopedDependencies selects a saved launch scope over the captured one with
// the canonical Profiles rule, at the point where the former process-level
// swap applied it. Every later consumer of this composition reads that scope.
func scopedDependencies(deps Dependencies, values []string, recorded bool) (Dependencies, error) {
	profiles, err := admissionProfiles(deps).ForRecord(values, recorded)
	if err != nil {
		return Dependencies{}, err
	}
	deps.Environment = profiles.Environment()
	return deps, nil
}

// continuationDependencies attaches the predecessor's recorded provider
// preparation contract to every candidate compiled for this successor. The
// production catalog owns the interpretation: a normal turn is a new task
// admitted through Catalog.SuccessorCandidate, while an interactive turn builds
// the current profile. Immutable reconstruction of an existing task stays on
// Catalog.ExistingCandidate. Injected profile hooks retain their test and
// acceptance behavior.
func continuationDependencies(deps Dependencies, predecessorMeta metarecord.MetaRecord) Dependencies {
	normalized := deps.normalized()
	if !normalized.useCatalogExisting {
		return normalized
	}
	normalized.PrepareCandidate = successorprofile.Prepare(normalized.Catalog, predecessorMeta)
	return normalized
}

func prepareMatchedProfileForRunner(deps Dependencies, root string, req taskspec.TaskRecord, meta metarecord.MetaRecord, store *taskdir.Store, currentExecutable, runnerOwnership string) (profile PreparedProfile, resultErr error) {
	return admissionProfiles(deps).ForRunner(root, req, meta, store, currentExecutable, runnerOwnership, deps.RunnerExecutable)
}

func prepareInspectionWorkerCandidate(deps Dependencies, root string, req taskspec.TaskRecord, meta *metarecord.MetaRecord) (providercandidate.ProfileCandidate, error) {
	return admissionProfiles(deps).ForWorker(root, req, meta)
}

// prepareInspectionTaskCandidate compiles a detached worker's candidate with
// the factory its admission used, in the binding's launch scope deps carries.
func prepareInspectionTaskCandidate(ctx context.Context, deps Dependencies, store *taskdir.Store, req taskspec.TaskRecord, meta *metarecord.MetaRecord) (providercandidate.ProfileCandidate, error) {
	deps, err := inspectionCandidateDependencies(ctx, deps, store, req, meta)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	return prepareInspectionWorkerCandidate(deps, store.Root, req, meta)
}

func inspectionCandidateDependencies(ctx context.Context, deps Dependencies, store *taskdir.Store, req taskspec.TaskRecord, meta *metarecord.MetaRecord) (Dependencies, error) {
	normalized := deps.normalized()
	predecessor, err := inspectionpredecessor.Select(ctx, store, req, meta, normalized.Catalog, normalized.useCatalogExisting)
	if err != nil {
		return Dependencies{}, err
	}
	if predecessor == nil {
		return deps, nil
	}
	return continuationDependencies(deps, *predecessor), nil
}

func freshPreflightProfile(deps Dependencies, root string, req taskspec.TaskRecord, meta metarecord.MetaRecord, scope execution.PreflightScope) (execution.Plan, error) {
	return admissionProfiles(deps).Fresh(root, req, meta, scope)
}
