package pi

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/execution"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providernative "github.com/hishamkaram/delegation-layer/internal/provider/native"
	piargs "github.com/hishamkaram/delegation-layer/internal/provider/pi/arguments"
	picontract "github.com/hishamkaram/delegation-layer/internal/provider/pi/contract"
	pienv "github.com/hishamkaram/delegation-layer/internal/provider/pi/environment"
	piidentity "github.com/hishamkaram/delegation-layer/internal/provider/pi/identity"
	piinteraction "github.com/hishamkaram/delegation-layer/internal/provider/pi/interaction"
	pipolicy "github.com/hishamkaram/delegation-layer/internal/provider/pi/policy"
	piruntime "github.com/hishamkaram/delegation-layer/internal/provider/pi/runtime"
	pisession "github.com/hishamkaram/delegation-layer/internal/provider/pi/session"
	pistartup "github.com/hishamkaram/delegation-layer/internal/provider/pi/startup"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// PrepareCandidate performs static command construction and describes the
// shared supervised runtime capability probe. The finalizer consumes only the
// nonsecret facts produced by that probe. environment is the caller's selected
// launch environment.
func PrepareCandidate(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	return prepareCandidate(request, nativeCurrentProfile, predicateref.PredicateRef{}, environment, environment, true)
}

// PrepareExistingCandidate retains the launch and policy contract recorded by
// an already admitted task. New native tasks use the native profile; older
// records continue through the legacy isolated preparation path. The caller's
// environment resolves the executable, and it is the launch environment only
// for a record that saved none.
func PrepareExistingCandidate(request taskspec.TaskRecord, meta taskmeta.MetaRecord, callerEnvironment []string) (providercandidate.ProfileCandidate, error) {
	profile := recordedProfile(meta)
	environment := callerEnvironment
	if meta.EnvironmentRecorded {
		environment = slices.Clone(meta.Environment)
	}
	return prepareCandidate(request, profile, meta.Predicate, environment, callerEnvironment, retainsStaticAdmission(meta, profile))
}

// recordedProfile selects the launch profile a record's predicate admitted
// under. It reads only compatibility, never launch values.
func recordedProfile(meta taskmeta.MetaRecord) profileKind {
	if !providernative.HasNativeProfile(meta) {
		return legacyProfile
	}
	if historicalNativePredicate(meta.Predicate) {
		return nativeHistoricalProfile
	}
	return nativeCurrentProfile
}

// retainsStaticAdmission reports whether the record is a current native task
// that was admitted by capability digest, so its static admission is kept.
func retainsStaticAdmission(meta taskmeta.MetaRecord, profile profileKind) bool {
	return meta.RuntimePreflightSHA256 != "" && profile == nativeCurrentProfile
}

type profileKind uint8

const (
	legacyProfile profileKind = iota
	nativeHistoricalProfile
	nativeCurrentProfile
)

// prepareCandidate launches with environmentValues and resolves the executable
// through scope, the environment the caller prepares under.
func prepareCandidate(request taskspec.TaskRecord, profile profileKind, storedPredicate predicateref.PredicateRef, environmentValues, scope []string, allowStaticAdmit bool) (providercandidate.ProfileCandidate, error) {
	native := profile != legacyProfile
	predicateReference, err := profilePredicateReference(profile, request, storedPredicate)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	environment, err := prepareCandidateEnvironment(request, profile, environmentValues)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	arguments, err := profileArguments(request, profile, environment)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	arguments, err = historicalArguments(arguments, request, environment, profile)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	cli, err := piruntime.ResolveExecutable(scope)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	legacyEffective, err := historicalEffectiveConfig(request, environment, cli.SHA256, native)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	requirements := profileRuntimeRequirements(profile, request.Mode, storedPredicate)
	definition, err := providerinspection.NewRuntimeInspectionDefinition(cli, request.CanonicalCwd, environment.Values, requirements)
	if err != nil {
		return providercandidate.ProfileCandidate{}, fmt.Errorf("%w: runtime inspection: %w", picontract.ErrUnsupportedProfile, err)
	}
	var capability string
	if profile == nativeCurrentProfile && allowStaticAdmit {
		capability, err = providerinspection.RuntimeCapabilityDigest(definition)
		if err != nil {
			return providercandidate.ProfileCandidate{}, err
		}
	}
	candidate := providercandidate.ProfileCandidate{
		Directory:     request.CanonicalCwd,
		WritableRoots: slices.Clone(environment.WritableRoots),
		Inspection:    &definition,
		Finalize: func(data json.RawMessage, _ time.Time) (providerprofile.PreparedProfile, error) {
			return finalizePreparedCandidate(request, native, arguments, environment, cli, legacyEffective, predicateReference, data)
		},
	}
	if capability != "" {
		candidate.Admit = func() (providerprofile.PreparedProfile, error) {
			return buildPreparedCandidate(request, true, arguments, environment, cli, legacyEffective, predicateReference, "", cli.SHA256, capability)
		}
	}
	return candidate, nil
}

func prepareCandidateEnvironment(request taskspec.TaskRecord, profile profileKind, environmentValues []string) (pienv.Profile, error) {
	native := profile != legacyProfile
	environment, err := pienv.Prepare(environmentValues, native)
	if err != nil {
		return pienv.Profile{}, err
	}
	if profile != nativeCurrentProfile || request.Mode != picontract.ModeReadOnly {
		return environment, nil
	}
	initialSessionDir := environment.SessionDir
	baseSessionDir, err := config.CanonicalizePath(filepath.Join(environment.AgentDir, "sessions"))
	if err != nil {
		return pienv.Profile{}, fmt.Errorf("%w: resolve Pi default session directory: %w", picontract.ErrUnsupportedProfile, err)
	}
	environment.SessionDir, err = pisession.Resolve(environment, request.CanonicalCwd)
	if err != nil {
		return pienv.Profile{}, err
	}
	if initialSessionDir != baseSessionDir {
		environment.WritableRoots = slices.DeleteFunc(environment.WritableRoots, func(root string) bool { return root == initialSessionDir })
	}
	if !pistartup.PathContains(baseSessionDir, environment.SessionDir) {
		environment.WritableRoots = append(environment.WritableRoots, environment.SessionDir)
	}
	environment.WritableRoots = append(environment.WritableRoots, baseSessionDir)
	slices.Sort(environment.WritableRoots)
	environment.WritableRoots = slices.Compact(environment.WritableRoots)
	// Pin the settings-derived directory in the admitted launch environment
	// so retries and continuations reuse the exact session location.
	environment.Values = pienv.PinSessionDirectory(environment.Values, environment.SessionDir)
	return environment, nil
}

func finalizePreparedCandidate(request taskspec.TaskRecord, native bool, arguments []string, environment pienv.Profile, cli providercli.CLIInfo, legacyEffective effectivepolicy.EffectiveConfig, predicateReference predicateref.PredicateRef, data json.RawMessage) (providerprofile.PreparedProfile, error) {
	facts, decodeErr := providerfacts.DecodeInspectionFacts(data)
	if decodeErr != nil || facts.Runtime == nil || facts.Native != nil {
		return providerprofile.PreparedProfile{}, fmt.Errorf("%w: invalid runtime inspection facts", picontract.ErrUnsupportedProfile)
	}
	runtime := *facts.Runtime
	if runtime.Executable != cli.Path || runtime.SHA256 != cli.SHA256 {
		return providerprofile.PreparedProfile{}, fmt.Errorf("%w: runtime executable changed during inspection", picontract.ErrUnsupportedProfile)
	}
	return buildPreparedCandidate(request, native, arguments, environment, cli, legacyEffective, predicateReference, runtime.Version, runtime.SHA256, "")
}

func profileArguments(request taskspec.TaskRecord, profile profileKind, environment pienv.Profile) ([]string, error) {
	switch profile {
	case nativeCurrentProfile:
		return piargs.JsonArgumentsForProfileWithSessionDir(request, true, true, environment.SessionDir)
	case nativeHistoricalProfile:
		return piargs.JsonArgumentsForProfile(request, true, false)
	case legacyProfile:
		return piargs.LegacyJSONArguments(request)
	default:
		return nil, fmt.Errorf("%w: unknown Pi profile kind", picontract.ErrUnsupportedProfile)
	}
}

func historicalArguments(arguments []string, request taskspec.TaskRecord, environment pienv.Profile, profile profileKind) ([]string, error) {
	if profile == nativeCurrentProfile && request.Mode == picontract.ModeReadOnly {
		if err := pistartup.ValidateStartupMigrations(request.CanonicalCwd, environment.AgentDir, environment.SessionDir); err != nil {
			return nil, err
		}
	}
	if profile != legacyProfile {
		return arguments, nil
	}
	if err := pistartup.ValidateStartupMigrations(request.CanonicalCwd, environment.AgentDir, environment.SessionDir); err != nil {
		return nil, err
	}
	return append(arguments, "--session-dir", environment.SessionDir), nil
}

func historicalEffectiveConfig(request taskspec.TaskRecord, environment pienv.Profile, runtimeSHA256 string, native bool) (effectivepolicy.EffectiveConfig, error) {
	if native {
		return effectivepolicy.EffectiveConfig{}, nil
	}
	sources, err := pipolicy.InspectPolicySources(environment.AgentDir, request.CanonicalCwd)
	if err != nil {
		return effectivepolicy.EffectiveConfig{}, err
	}
	return pipolicy.EffectivePolicy(request, environment, runtimeSHA256, sources)
}

func profileRuntimeRequirements(profile profileKind, mode string, storedPredicate predicateref.PredicateRef) providercontract.RuntimeCapability {
	switch profile {
	case nativeCurrentProfile:
		return piruntime.RuntimeRequirements(mode)
	case nativeHistoricalProfile:
		if storedPredicate.Equal(picontract.WorkspaceWriteV7Reference()) {
			return piruntime.WorkspaceWriteV7RuntimeRequirements()
		}
		return piruntime.HistoricalNativeRuntimeRequirements()
	case legacyProfile:
		return piruntime.LegacyRuntimeRequirements()
	default:
		return providercontract.RuntimeCapability{}
	}
}

func buildPreparedCandidate(request taskspec.TaskRecord, native bool, arguments []string, environment pienv.Profile, cli providercli.CLIInfo, legacyEffective effectivepolicy.EffectiveConfig, predicateReference predicateref.PredicateRef, observedVersion, runtimeSHA256, preflightSHA256 string) (providerprofile.PreparedProfile, error) {
	effective, err := finalizedEffectiveConfig(request, native, environment, legacyEffective, runtimeSHA256)
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	prepared := providerprofile.PreparedProfile{
		Plan: execution.Plan{
			Executable: cli.Path, ExecutableSHA256: cli.SHA256, Arguments: slices.Clone(arguments), Directory: request.CanonicalCwd,
			Environment: slices.Clone(environment.Values), Predicate: predicateReference,
		},
		ObservedVersion:        observedVersion,
		RuntimePreflightSHA256: preflightSHA256,
		Effective:              effectivepolicy.CloneEffectiveConfig(effective),
		WritableRoots:          slices.Clone(environment.WritableRoots),
	}
	if request.RequestedConfig.Interactive {
		prepared.Interaction = func(expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error) {
			return piinteraction.NewProtocol(request, expected, record)
		}
	} else {
		prepared.Identity = func(expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.IdentityObserver, error) {
			return piidentity.NewIdentityObserver(expected, record)
		}
	}
	if err := prepared.ValidateAdmission(request); err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	return prepared, nil
}

func finalizedEffectiveConfig(request taskspec.TaskRecord, native bool, environment pienv.Profile, legacyEffective effectivepolicy.EffectiveConfig, runtimeSHA256 string) (effectivepolicy.EffectiveConfig, error) {
	if native {
		approval, err := nativeApproval(request.Mode)
		if err != nil {
			return effectivepolicy.EffectiveConfig{}, err
		}
		return providernative.NativeEffectiveConfig(request, environment.WritableRoots, runtimeSHA256, approval)
	}
	return legacyEffective, nil
}

func nativeApproval(mode string) (string, error) {
	switch mode {
	case picontract.ModeReadOnly:
		return "read-only", nil
	case picontract.ModeWorkspaceWrite:
		return "provider-native", nil
	default:
		return "", fmt.Errorf("%w: unsupported Pi native permission mode", picontract.ErrUnsupportedProfile)
	}
}

// currentReference names the evidence policy of a fresh task, which depends on
// the transport that the request selects.
func currentReference(request taskspec.TaskRecord) predicateref.PredicateRef {
	if request.RequestedConfig.Interactive {
		return picontract.InteractiveReference(request.Mode)
	}
	return picontract.ReferenceForMode(request.Mode)
}

// profilePredicateReference keeps a recorded policy and refuses one of the
// other transport, because its rules cannot read this task's output.
func profilePredicateReference(profile profileKind, request taskspec.TaskRecord, stored predicateref.PredicateRef) (predicateref.PredicateRef, error) {
	if request.RequestedConfig.Interactive {
		current := picontract.InteractiveReference(request.Mode)
		fresh := stored.Equal(predicateref.PredicateRef{})
		if profile != nativeCurrentProfile || !fresh && !stored.Equal(current) {
			return predicateref.PredicateRef{}, fmt.Errorf("%w: stored Pi predicate is not interactive", picontract.ErrUnsupportedProfile)
		}
		return current, nil
	}
	if stored.Equal(picontract.InteractiveReference(request.Mode)) {
		return predicateref.PredicateRef{}, fmt.Errorf("%w: stored Pi predicate is interactive", picontract.ErrUnsupportedProfile)
	}
	if profile == legacyProfile {
		return picontract.LegacyReference(), nil
	}
	if supersededReference(request.Mode, stored) {
		return stored, nil
	}
	return picontract.ReferenceForMode(request.Mode), nil
}

// supersededReference reports whether an ordinary task of mode was recorded
// under an earlier revision that it must keep.
func supersededReference(mode string, stored predicateref.PredicateRef) bool {
	versions := []string{"3", "4", "5", "7", "8", "9"}
	if mode == picontract.ModeReadOnly {
		versions = []string{"2", "3", "4", "5", "6", "9"}
	}
	return slices.ContainsFunc(versions, func(version string) bool {
		return stored.Equal(picontract.ReferenceForVersion(mode, version))
	})
}

func historicalNativePredicate(reference predicateref.PredicateRef) bool {
	return reference.Equal(picontract.ReadOnlyV2Reference()) ||
		reference.Equal(picontract.ReadOnlyV3Reference()) ||
		reference.Equal(picontract.ReadOnlyV4Reference()) ||
		reference.Equal(picontract.ReadOnlyV5Reference()) ||
		reference.Equal(picontract.WorkspaceWriteV3Reference()) ||
		reference.Equal(picontract.WorkspaceWriteV4Reference()) ||
		reference.Equal(picontract.WorkspaceWriteV5Reference()) ||
		reference.Equal(picontract.WorkspaceWriteV7Reference())
}
