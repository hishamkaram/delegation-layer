package opencode

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	acpprotocol "github.com/hishamkaram/delegation-layer/internal/provider/opencode/acp"
	ocargs "github.com/hishamkaram/delegation-layer/internal/provider/opencode/arguments"
	ocenv "github.com/hishamkaram/delegation-layer/internal/provider/opencode/environment"
	oclaunch "github.com/hishamkaram/delegation-layer/internal/provider/opencode/launch"
	oclegacy "github.com/hishamkaram/delegation-layer/internal/provider/opencode/legacy"
	"github.com/hishamkaram/delegation-layer/internal/provider/opencode/nativemode"
	runidentity "github.com/hishamkaram/delegation-layer/internal/provider/opencode/runstream/identity"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// PrepareCandidate performs static preparation for OpenCode's native ACP
// profile. The provider owns configuration, extensions, authentication, and
// permission resolution; the core still owns the supervised runtime
// capability probe and the single stdio transport. environment is the caller's
// selected launch environment.
func PrepareCandidate(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	return prepareCandidate(request, environment, oclaunch.ACP, nil, acpprotocol.CurrentReference(request.Mode, request.RequestedConfig.Interactive), true)
}

// PrepareExistingCandidate selects the preparation contract recorded by an
// already admitted task. Its recorded profile revision selects the launch
// dialect, so historical tasks retain the policy inspection, runtime
// capability probe, launch flags, and predicate they recorded. The caller's
// environment resolves the executable, and it is the launch environment only
// for a record that saved none.
func PrepareExistingCandidate(request taskspec.TaskRecord, meta taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	dialect, err := oclaunch.ForRecord(meta)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	reference, err := dialect.RecordedPredicate(request.Mode, meta.Predicate)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	return prepareCandidate(request, environment, dialect, &meta, reference, meta.RuntimePreflightSHA256 != "" && dialect.Native())
}

// prepareCandidate prepares dialect for request. meta, when present, supplies
// the recorded environment and writable roots; scope resolves the executable
// and is the launch environment only when meta saved none. predicateReference
// is the output contract selected by the caller.
func prepareCandidate(request taskspec.TaskRecord, scope []string, dialect oclaunch.Dialect, meta *taskmeta.MetaRecord, predicateReference predicateref.PredicateRef, allowStaticAdmit bool) (providercandidate.ProfileCandidate, error) {
	if err := validateInteractive(request, dialect, predicateReference); err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	native := dialect.Native()
	arguments, err := ocargs.Run(request, dialect)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	environment, err := ocenv.Select(scope, native, meta)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	cli, err := resolveExecutable(scope)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	launchEnvironment, err := ocenv.ForLaunch(request, environment, native, meta)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	definition, err := candidateInspection(cli, request, launchEnvironment, dialect)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	if !native {
		err = validateLegacyPreparation(request, environment, cli.SHA256)
		if err != nil {
			return providercandidate.ProfileCandidate{}, err
		}
	}
	var capability string
	if native && allowStaticAdmit {
		capability, err = providerinspection.RuntimeCapabilityDigest(definition)
		if err != nil {
			return providercandidate.ProfileCandidate{}, err
		}
	}
	candidate := providercandidate.ProfileCandidate{
		Directory:     request.CanonicalCwd,
		WritableRoots: slices.Clone(environment.WritableRoots),
		Inspection:    &definition,
		Finalize:      candidateFinalizer(request, arguments, launchEnvironment, cli, environment, dialect, predicateReference),
	}
	if capability != "" {
		candidate.Admit = func() (providerprofile.PreparedProfile, error) {
			return buildNativePreparedProfile(request, arguments, launchEnvironment, cli, environment, dialect, predicateReference, "", cli.SHA256, capability)
		}
	}
	return candidate, nil
}

// validateInteractive requires the output contract and the launch dialect to
// fit the request: only ACP carries questions and guidance, and only the
// interactive contract can read them back.
func validateInteractive(request taskspec.TaskRecord, dialect oclaunch.Dialect, reference predicateref.PredicateRef) error {
	interactive := request.RequestedConfig.Interactive
	if interactive && dialect != oclaunch.ACP {
		return fmt.Errorf("%w: this OpenCode session cannot continue as an interactive task", nativemode.ErrUnsupportedProfile)
	}
	if interactive != reference.Equal(acpprotocol.InteractiveReferenceForMode(request.Mode)) {
		return fmt.Errorf("%w: OpenCode ACP predicate does not match the interactive request", nativemode.ErrUnsupportedProfile)
	}
	return nil
}

func candidateInspection(cli providercli.CLIInfo, request taskspec.TaskRecord, environment []string, dialect oclaunch.Dialect) (providerinspection.InspectionDefinition, error) {
	requirements, err := dialect.Requirements()
	if err != nil {
		return providerinspection.InspectionDefinition{}, err
	}
	definition, err := providerinspection.NewRuntimeInspectionDefinition(cli, request.CanonicalCwd, environment, requirements)
	if err != nil {
		return providerinspection.InspectionDefinition{}, fmt.Errorf("%w: runtime inspection: %w", nativemode.ErrUnsupportedProfile, err)
	}
	if dialect.Native() {
		return definition, nil
	}
	return oclegacy.ConfigureInspection(definition, request.Mode, request.CanonicalCwd)
}

func validateLegacyPreparation(request taskspec.TaskRecord, environment ocenv.Profile, runtimeSHA256 string) error {
	_, err := oclegacy.EffectivePolicy(request, environment, runtimeSHA256, "")
	return err
}

func candidateFinalizer(request taskspec.TaskRecord, arguments, launchEnvironment []string, cli providercli.CLIInfo, environment ocenv.Profile, dialect oclaunch.Dialect, predicateReference predicateref.PredicateRef) func(json.RawMessage, time.Time) (providerprofile.PreparedProfile, error) {
	if dialect.Native() {
		return func(data json.RawMessage, _ time.Time) (providerprofile.PreparedProfile, error) {
			return finalizeCandidate(request, arguments, launchEnvironment, cli, environment, dialect, predicateReference, data)
		}
	}
	return func(data json.RawMessage, _ time.Time) (providerprofile.PreparedProfile, error) {
		return finalizeLegacyCandidate(request, arguments, launchEnvironment, cli, environment, predicateReference, data)
	}
}

// finalizeCandidate accepts only the supervised runtime facts needed by the
// current native profile. Native OpenCode policy is intentionally not projected
// into admission facts.
func finalizeCandidate(request taskspec.TaskRecord, arguments, launchEnvironment []string, cli providercli.CLIInfo, environment ocenv.Profile, dialect oclaunch.Dialect, predicateReference predicateref.PredicateRef, data json.RawMessage) (providerprofile.PreparedProfile, error) {
	facts, decodeErr := providerfacts.DecodeInspectionFacts(data)
	if decodeErr != nil || facts.Runtime == nil || facts.Native != nil {
		return providerprofile.PreparedProfile{}, fmt.Errorf("%w: invalid runtime inspection facts", nativemode.ErrUnsupportedProfile)
	}
	runtime := *facts.Runtime
	if runtime.Executable != cli.Path || runtime.SHA256 != cli.SHA256 {
		return providerprofile.PreparedProfile{}, fmt.Errorf("%w: runtime executable changed during inspection", nativemode.ErrUnsupportedProfile)
	}
	return buildNativePreparedProfile(request, arguments, launchEnvironment, cli, environment, dialect, predicateReference, runtime.Version, runtime.SHA256, "")
}

func buildNativePreparedProfile(request taskspec.TaskRecord, arguments, launchEnvironment []string, cli providercli.CLIInfo, environment ocenv.Profile, dialect oclaunch.Dialect, predicateReference predicateref.PredicateRef, observedVersion, runtimeSHA256, preflightSHA256 string) (providerprofile.PreparedProfile, error) {
	approval, err := dialect.Approval(request.Mode)
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	effective, err := dialect.NativeEffectiveConfig(request, environment.WritableRoots, runtimeSHA256, approval)
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	prepared := providerprofile.PreparedProfile{
		Plan: execution.Plan{
			Executable: cli.Path, ExecutableSHA256: cli.SHA256, Arguments: slices.Clone(arguments), Directory: request.CanonicalCwd,
			Environment: slices.Clone(launchEnvironment), Predicate: predicateReference,
		},
		ObservedVersion:        observedVersion,
		RuntimePreflightSHA256: preflightSHA256,
		Effective:              effectivepolicy.CloneEffectiveConfig(effective),
		WritableRoots:          slices.Clone(environment.WritableRoots),
	}
	// An ACP protocol is the sole stdout observer and records the exact native
	// session itself, so its profile has no identity observer.
	switch {
	case dialect == oclaunch.ACP && request.RequestedConfig.Interactive:
		prepared.Interaction = func(expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error) {
			return acpprotocol.NewInteraction(request, expected, record)
		}
	case dialect == oclaunch.ACP:
		prepared.Protocol = func(expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.Protocol, error) {
			return acpprotocol.NewProtocol(request, expected, record)
		}
	default:
		prepared.Identity = func(expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.IdentityObserver, error) {
			return runidentity.NewIdentityObserver(request.TaskID, expected, record)
		}
	}
	if validateErr := prepared.ValidateAdmission(request); validateErr != nil {
		return providerprofile.PreparedProfile{}, validateErr
	}
	return prepared, nil
}

func finalizeLegacyCandidate(request taskspec.TaskRecord, arguments, launchEnvironment []string, cli providercli.CLIInfo, environment ocenv.Profile, predicateReference predicateref.PredicateRef, data json.RawMessage) (providerprofile.PreparedProfile, error) {
	facts, decodeErr := providerfacts.DecodeInspectionFacts(data)
	if decodeErr != nil || facts.Runtime == nil || len(facts.Native) == 0 {
		return providerprofile.PreparedProfile{}, fmt.Errorf("%w: invalid runtime inspection facts", nativemode.ErrUnsupportedProfile)
	}
	nativeConfigSHA256, policyErr := oclegacy.NativePolicyDigest(request.Mode, facts.Native)
	if policyErr != nil {
		return providerprofile.PreparedProfile{}, policyErr
	}
	runtime := *facts.Runtime
	if runtime.Executable != cli.Path || runtime.SHA256 != cli.SHA256 {
		return providerprofile.PreparedProfile{}, fmt.Errorf("%w: runtime executable changed during inspection", nativemode.ErrUnsupportedProfile)
	}
	effective, effectiveErr := oclegacy.EffectivePolicy(request, environment, runtime.SHA256, nativeConfigSHA256)
	if effectiveErr != nil {
		return providerprofile.PreparedProfile{}, effectiveErr
	}
	prepared := providerprofile.PreparedProfile{
		Plan: execution.Plan{
			Executable: cli.Path, ExecutableSHA256: cli.SHA256, Arguments: slices.Clone(arguments), Directory: request.CanonicalCwd,
			Environment: slices.Clone(launchEnvironment), Predicate: predicateReference,
		},
		ObservedVersion: runtime.Version,
		Effective:       effectivepolicy.CloneEffectiveConfig(effective),
		WritableRoots:   slices.Clone(environment.WritableRoots),
		Identity: func(expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.IdentityObserver, error) {
			return runidentity.NewIdentityObserver(request.TaskID, expected, record)
		},
	}
	if validateErr := prepared.Validate(request); validateErr != nil {
		return providerprofile.PreparedProfile{}, validateErr
	}
	return prepared, nil
}
