package claude

import (
	"encoding/json"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	clargs "github.com/hishamkaram/delegation-layer/internal/provider/claude/arguments"
	clenv "github.com/hishamkaram/delegation-layer/internal/provider/claude/environment"
	clidentity "github.com/hishamkaram/delegation-layer/internal/provider/claude/identity"
	clhistorical "github.com/hishamkaram/delegation-layer/internal/provider/claude/legacy"
	clpolicy "github.com/hishamkaram/delegation-layer/internal/provider/claude/policy"
	clruntime "github.com/hishamkaram/delegation-layer/internal/provider/claude/runtime"
	clselection "github.com/hishamkaram/delegation-layer/internal/provider/claude/selection"
	clstream "github.com/hishamkaram/delegation-layer/internal/provider/claude/stream"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providernative "github.com/hishamkaram/delegation-layer/internal/provider/native"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	"github.com/hishamkaram/delegation-layer/internal/task/launchfiles"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// PrepareCandidate resolves the native launch plan and describes the shared
// runtime capability probe. Claude owns configuration, authentication, and
// permission policy; the adapter retains only request and runtime checks.
// environment is the caller's selected launch environment; the adapter never
// reads the process environment.
func PrepareCandidate(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	return prepareNativeCandidateWithContract(request, environment, nil, nil, clselection.Options{}, true)
}

func prepareExistingNativeCandidate(request taskspec.TaskRecord, meta taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	var recordedRoots []string
	if meta.EffectiveConfig.Policy != nil {
		recordedRoots = meta.EffectiveConfig.Policy.WritableRoots
	}
	options, err := clselection.Recorded(request, meta)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	return prepareNativeCandidateWithContract(request, environment, meta.Environment, recordedRoots, options, meta.RuntimePreflightSHA256 != "")
}

// prepareNativeCandidateWithContract launches with recordedEnvironment when the
// task saved one, and otherwise with the caller's scope. The executable is
// always resolved through scope, the environment the caller prepares under.
func prepareNativeCandidateWithContract(request taskspec.TaskRecord, scope, recordedEnvironment, recordedRoots []string, options clselection.Options, allowStaticAdmit bool) (providercandidate.ProfileCandidate, error) {
	options, err := clselection.Normalize(request, options)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	arguments, inputs, err := clargs.PrintArgumentsWithPermission(request, options.PermissionMode, options.PredicateReference)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	environment, err := clenv.ForLaunch(request.Mode, options.PermissionMode, request.RequestedConfig.Interactive, scope, recordedEnvironment, recordedRoots)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	cli, err := clruntime.ResolveExecutable(scope)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	environment.RuntimeSHA256 = cli.SHA256
	definition, err := providerinspection.NewRuntimeInspectionDefinition(cli, request.CanonicalCwd, environment.Values, clruntime.ForPredicate(request, options.PredicateReference))
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	var definitionDigest string
	definition, definitionDigest, err = definition.Snapshot()
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	var capability string
	if allowStaticAdmit {
		capability, err = providerinspection.RuntimeCapabilityDigest(definition)
		if err != nil {
			return providercandidate.ProfileCandidate{}, err
		}
	}
	candidate := providercandidate.ProfileCandidate{
		Directory:     request.CanonicalCwd,
		WritableRoots: slices.Clone(environment.WritableRoots),
		Inspection:    &definition,
		Finalize: func(data json.RawMessage, now time.Time) (providerprofile.PreparedProfile, error) {
			return finalizeNativePreparedProfileWithContract(request, arguments, inputs, cli, environment, definitionDigest, data, now, options)
		},
	}
	if capability != "" {
		candidate.Admit = func() (providerprofile.PreparedProfile, error) {
			return buildNativePreparedProfile(request, arguments, inputs, cli, environment, options, "", cli.SHA256, capability)
		}
	}
	return candidate, nil
}

// PrepareExistingCandidate selects the launch and policy contract recorded by
// an already admitted task. Native tasks use the current provider-owned plan;
// older portable and OAuth records retain their historical branches.
// The caller's environment resolves the executable, and it is the launch
// environment only where the record saved none.
func PrepareExistingCandidate(request taskspec.TaskRecord, meta taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	if providernative.HasNativeProfile(meta) {
		return prepareExistingNativeCandidate(request, meta, environment)
	}
	if !clpolicy.HasLegacyNativePolicy(meta) {
		return clhistorical.Portable(request, meta.Predicate, environment)
	}
	return clhistorical.OAuth(request, meta.Predicate, environment, clpolicy.LegacyPolicyProof(meta))
}

func buildNativePreparedProfile(request taskspec.TaskRecord, arguments []string, inputs []launchfiles.InputFile, cli providercli.CLIInfo, environment clenv.Profile, options clselection.Options, observedVersion, runtimeSHA256, preflightSHA256 string) (providerprofile.PreparedProfile, error) {
	effective, err := providernative.NativeEffectiveConfig(request, environment.WritableRoots, runtimeSHA256, options.PermissionMode)
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	prepared := providerprofile.PreparedProfile{
		Plan: execution.Plan{
			Executable: cli.Path, ExecutableSHA256: cli.SHA256, Arguments: slices.Clone(arguments), Directory: request.CanonicalCwd,
			Environment: slices.Clone(environment.Values), Predicate: options.PredicateReference, InputFiles: slices.Clone(inputs),
		},
		ObservedVersion:        observedVersion,
		RuntimePreflightSHA256: preflightSHA256,
		Effective:              effective,
		WritableRoots:          slices.Clone(environment.WritableRoots),
		Identity: func(expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.IdentityObserver, error) {
			return clidentity.NewIdentityObserver(request.RootID, request.TaskID, expected, record)
		},
	}
	if request.RequestedConfig.Interactive {
		prepared.Identity = nil
		prepared.Interaction = func(expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error) {
			return clstream.NewInteraction(request, expected, record, options.PredicateReference)
		}
	}
	if err = prepared.ValidateAdmission(request); err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	return prepared, nil
}

func finalizeNativePreparedProfileWithContract(
	request taskspec.TaskRecord,
	arguments []string,
	inputs []launchfiles.InputFile,
	cli providercli.CLIInfo,
	environment clenv.Profile,
	definitionDigest string,
	data json.RawMessage,
	_ time.Time,
	options clselection.Options,
) (providerprofile.PreparedProfile, error) {
	runtime, proofErr := clruntime.RuntimeOnly(cli, definitionDigest, data)
	if proofErr != nil {
		return providerprofile.PreparedProfile{}, proofErr
	}
	options, err := clselection.Normalize(request, options)
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	return buildNativePreparedProfile(request, arguments, inputs, cli, environment, options, runtime.Version, runtime.SHA256, "")
}
