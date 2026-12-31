package plan

import (
	"encoding/json"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	ccrcontract "github.com/hishamkaram/delegation-layer/internal/provider/ccr/contract"
	clidentity "github.com/hishamkaram/delegation-layer/internal/provider/claude/identity"
	clstream "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providernative "github.com/hishamkaram/delegation-layer/internal/provider/native"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

func Finalize(request taskspec.TaskRecord, args []string, permission string, cli providercli.CLIInfo, environment, roots []string, reference predicateref.PredicateRef, data json.RawMessage) (providerprofile.PreparedProfile, error) {
	facts, err := providerfacts.DecodeInspectionFacts(data)
	if err != nil || facts.Runtime == nil || facts.Runtime.Executable != cli.Path || facts.Runtime.SHA256 != cli.SHA256 {
		return providerprofile.PreparedProfile{}, providercontract.ErrProfileUnavailable
	}
	effective, err := providernative.NativeEffectiveConfig(request, roots, cli.SHA256, permission)
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	profile := providerprofile.PreparedProfile{
		Plan:            execution.Plan{Executable: cli.Path, ExecutableSHA256: cli.SHA256, Arguments: slices.Clone(args), Directory: request.CanonicalCwd, Environment: slices.Clone(environment), Predicate: reference},
		ObservedVersion: facts.Runtime.Version, Effective: effective, WritableRoots: slices.Clone(roots),
		Identity: func(expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.IdentityObserver, error) {
			return clidentity.NewStreamIdentityObserver(ccrcontract.Provider, request.RootID, request.TaskID, expected, record)
		},
	}
	if request.RequestedConfig.Interactive {
		profile.Identity = nil
		profile.Interaction = func(expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error) {
			return clstream.NewGuidanceInteraction(request, expected, record, reference)
		}
	}
	if err = profile.Validate(request); err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	return profile, nil
}
