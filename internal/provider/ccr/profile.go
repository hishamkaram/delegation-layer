package ccr

import (
	"encoding/json"
	"slices"
	"time"

	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	ccrargs "github.com/hishamkaram/delegation-layer/internal/provider/ccr/arguments"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	ccrenv "github.com/hishamkaram/delegation-layer/internal/provider/ccr/environment"
	ccrplan "github.com/hishamkaram/delegation-layer/internal/provider/ccr/plan"
	ccrroute "github.com/hishamkaram/delegation-layer/internal/provider/ccr/route"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// PrepareCandidate prepares a fresh CCR task in the caller's selected environment.
func PrepareCandidate(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	return prepareFresh(request, environment, predicateref.PredicateRef{})
}

// prepareFresh prepares a new task, whether it starts or continues a session:
// the caller's environment alone decides its launch.
func prepareFresh(request taskspec.TaskRecord, environment []string, reference predicateref.PredicateRef) (providercandidate.ProfileCandidate, error) {
	launch, roots, err := ccrenv.Native(environment, request.RequestedConfig.Interactive)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	return prepare(request, environment, launch, roots, reference)
}

// PrepareExistingCandidate reconstructs a task from its recorded environment
// only; a record without one is rejected and no caller environment substitutes.
// The caller's scope only resolves the executable.
func PrepareExistingCandidate(request taskspec.TaskRecord, meta taskmeta.MetaRecord, scope []string) (providercandidate.ProfileCandidate, error) {
	if !meta.EnvironmentRecorded {
		return providercandidate.ProfileCandidate{}, taskfault.ErrIdentityMismatch
	}
	launch, roots, err := ccrenv.Recorded(meta.Environment, request.RequestedConfig.Interactive)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	if policy := meta.EffectiveConfig.Policy; policy != nil && policy.WritableRoots != nil {
		roots = slices.Clone(policy.WritableRoots)
	}
	return prepare(request, scope, launch, roots, meta.Predicate)
}

// prepare launches in environment and resolves the executable through scope, the
// environment the caller prepares under.
func prepare(request taskspec.TaskRecord, scope, environment, roots []string, reference predicateref.PredicateRef) (providercandidate.ProfileCandidate, error) {
	cli, err := providercli.LocateCLI("ccr", scope)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	definition, err := providerinspection.NewRuntimeInspectionDefinition(cli, request.CanonicalCwd, environment, ccrcontract.RuntimeRequirements())
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	definition, err = ccrroute.Definition(request, reference, definition)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	return providercandidate.ProfileCandidate{
		Directory: request.CanonicalCwd, WritableRoots: slices.Clone(roots), Inspection: &definition,
		AcceptRefreshedNativeFacts: ccrroute.RefreshedFactsDecision(reference, request.Mode),
		Finalize: func(data json.RawMessage, _ time.Time) (providerprofile.PreparedProfile, error) {
			revision, selectedReference, selectionErr := ccrroute.Select(reference, request, data)
			if selectionErr != nil {
				return providerprofile.PreparedProfile{}, selectionErr
			}
			args, permission, argumentErr := ccrargs.ForPreparation(request, revision)
			if argumentErr != nil {
				return providerprofile.PreparedProfile{}, argumentErr
			}
			return ccrplan.Finalize(request, args, permission, cli, environment, roots, selectedReference, data)
		},
	}, nil
}
