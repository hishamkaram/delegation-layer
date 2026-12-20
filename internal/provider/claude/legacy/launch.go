package legacy

import (
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	clargs "github.com/hishamkaram/delegation-layer/internal/provider/claude/arguments"
	clenv "github.com/hishamkaram/delegation-layer/internal/provider/claude/environment"
	clidentity "github.com/hishamkaram/delegation-layer/internal/provider/claude/identity"
	clsource "github.com/hishamkaram/delegation-layer/internal/provider/claude/policysource"
	clruntime "github.com/hishamkaram/delegation-layer/internal/provider/claude/runtime"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/launchfiles"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

type launch struct {
	request     taskspec.TaskRecord
	arguments   []string
	inputs      []launchfiles.InputFile
	cli         providercli.CLIInfo
	environment clenv.Profile
	sources     []effectivepolicy.PolicySourceDigest
}

func resolve(request taskspec.TaskRecord, scope []string) (launch, error) {
	arguments, inputs, err := clargs.LegacyPrintArguments(request)
	if err != nil {
		return launch{}, err
	}
	environment, err := clenv.Prepare(scope)
	if err != nil {
		return launch{}, err
	}
	cli, err := clruntime.ResolveExecutable(scope)
	if err != nil {
		return launch{}, err
	}
	environment.RuntimeSHA256 = cli.SHA256
	sources, err := clsource.Resolve(request, environment)
	if err != nil {
		return launch{}, err
	}
	return launch{request: request, arguments: arguments, inputs: inputs, cli: cli, environment: environment, sources: sources}, nil
}

func (plan launch) build(predicateReference predicateref.PredicateRef, version string, effective effectivepolicy.EffectiveConfig) (providerprofile.PreparedProfile, error) {
	request, cli, environment := plan.request, plan.cli, plan.environment
	arguments, inputs := plan.arguments, plan.inputs
	prepared := providerprofile.PreparedProfile{
		Plan: execution.Plan{
			Executable: cli.Path, ExecutableSHA256: cli.SHA256, Arguments: slices.Clone(arguments), Directory: request.CanonicalCwd,
			Environment: slices.Clone(environment.Values), Predicate: predicateReference, InputFiles: slices.Clone(inputs),
		},
		ObservedVersion: version, Effective: effective, WritableRoots: slices.Clone(environment.WritableRoots),
		Identity: func(expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.IdentityObserver, error) {
			return clidentity.NewIdentityObserver(request.RootID, request.TaskID, expected, record)
		},
	}
	if err := prepared.Validate(request); err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	return prepared, nil
}
