package codex

import (
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	providercandidate "github.com/hishamkaram/delegation-layer/internal/provider/candidate"
	providercli "github.com/hishamkaram/delegation-layer/internal/provider/cli"
	cxargs "github.com/hishamkaram/delegation-layer/internal/provider/codex/arguments"
	cxcontract "github.com/hishamkaram/delegation-layer/internal/provider/codex/contract"
	cxenv "github.com/hishamkaram/delegation-layer/internal/provider/codex/environment"
	cxidentity "github.com/hishamkaram/delegation-layer/internal/provider/codex/identity"
	cxinteraction "github.com/hishamkaram/delegation-layer/internal/provider/codex/interaction"
	cxmanaged "github.com/hishamkaram/delegation-layer/internal/provider/codex/managed"
	cxpolicy "github.com/hishamkaram/delegation-layer/internal/provider/codex/policy"
	cxruntime "github.com/hishamkaram/delegation-layer/internal/provider/codex/runtime"
	"github.com/hishamkaram/delegation-layer/internal/provider/codex/taskdirectory"
	providercontract "github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerenvironment "github.com/hishamkaram/delegation-layer/internal/provider/environment"
	providerfacts "github.com/hishamkaram/delegation-layer/internal/provider/facts"
	providerinspection "github.com/hishamkaram/delegation-layer/internal/provider/inspection"
	providernative "github.com/hishamkaram/delegation-layer/internal/provider/native"
	providerprofile "github.com/hishamkaram/delegation-layer/internal/provider/profile"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	"github.com/hishamkaram/delegation-layer/internal/task/launchfiles"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// PrepareCandidate performs static preparation only. The shared inspection
// worker owns the provider CLI capability probe before the finalizer receives
// its nonsecret runtime facts. environment is the caller's selected launch
// environment.
func PrepareCandidate(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	return prepareCandidate(request, candidateInputs{native: true, providerID: cxcontract.Provider, allowStaticAdmit: true, environment: environment, lookupScope: environment})
}

// PrepareReviewCandidate prepares the read-only native Codex review operation.
func PrepareReviewCandidate(request taskspec.TaskRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	return prepareCandidate(request, candidateInputs{native: true, providerID: cxcontract.ReviewProvider, review: true, allowStaticAdmit: true, environment: environment, lookupScope: environment})
}

// PrepareExistingCandidate retains the launch and policy contract recorded by
// an already admitted task. New native tasks use the native profile; older
// records continue through the legacy isolated preparation path. The caller's
// environment resolves the executable, and it is the launch environment only
// for a legacy record that saved none.
func PrepareExistingCandidate(request taskspec.TaskRecord, meta taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	inputs := recordedInputs(meta)
	inputs.environment, inputs.lookupScope = existingEnvironment(meta, environment), environment
	return prepareCandidate(request, inputs)
}

// PrepareSuccessorCandidate prepares a new exact-session continuation task. The
// predecessor's immutable record decides only compatibility: its native or
// legacy profile, stored predicate, and whether static admission is eligible.
// The caller's environment alone selects the successor's filtered launch
// values, derived writable roots, capability digest, and executable lookup, so
// nothing the predecessor saved is copied forward and an invalid caller
// environment fails instead of falling back to the record. An interactive
// predicate describes only the predecessor's protocol, so an ordinary successor
// takes the current exec predicate instead.
func PrepareSuccessorCandidate(request taskspec.TaskRecord, predecessor taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	if request.RequestedConfig.Interactive {
		return PrepareCandidate(request, environment)
	}
	inputs := recordedInputs(predecessor)
	if _, interactive := cxinteraction.RevisionOf(inputs.storedPredicate, request.Mode); interactive {
		inputs.storedPredicate = cxcontract.ReferenceForMode(request.Mode)
	}
	inputs.environment, inputs.lookupScope = environment, environment
	return prepareCandidate(request, inputs)
}

// recordedInputs derives the compatibility choices a codex:exec record makes
// for every later preparation: its profile, predicate, and eligibility for
// static admission. The caller completes the environment selection.
func recordedInputs(meta taskmeta.MetaRecord) candidateInputs {
	native := providernative.HasNativeProfile(meta)
	return candidateInputs{
		native: native, storedPredicate: meta.Predicate, providerID: cxcontract.Provider,
		allowStaticAdmit: meta.RuntimePreflightSHA256 != "" && native,
	}
}

// PrepareExistingReviewCandidate reconstructs a previously admitted review.
func PrepareExistingReviewCandidate(request taskspec.TaskRecord, meta taskmeta.MetaRecord, environment []string) (providercandidate.ProfileCandidate, error) {
	return prepareCandidate(request, candidateInputs{
		native: true, storedPredicate: meta.Predicate, providerID: cxcontract.ReviewProvider, review: true,
		allowStaticAdmit: meta.RuntimePreflightSHA256 != "", environment: existingEnvironment(meta, environment), lookupScope: environment,
	})
}

// candidateInputs names everything prepareCandidate needs besides the request.
// environment is the explicit launch environment: the caller's for a new task,
// the saved one for an existing task, so reconstruction never depends on which
// process environment the calling command happens to run under. lookupScope
// is the caller's environment, which alone resolves the executable.
type candidateInputs struct {
	native           bool
	storedPredicate  predicateref.PredicateRef
	providerID       string
	review           bool
	allowStaticAdmit bool
	environment      []string
	lookupScope      []string
}

// existingEnvironment reads the saved launch environment. Only a legacy record
// that never persisted one falls back to the caller's selected environment.
func existingEnvironment(meta taskmeta.MetaRecord, callerEnvironment []string) []string {
	if values, recorded := providerenvironment.RecordedEnvironment(meta); recorded {
		return values
	}
	return callerEnvironment
}

func prepareCandidate(request taskspec.TaskRecord, inputs candidateInputs) (providercandidate.ProfileCandidate, error) {
	native, storedPredicate, providerID, review := inputs.native, inputs.storedPredicate, inputs.providerID, inputs.review
	predicateReference := profilePredicateReference(request.Mode, storedPredicate, providerID)
	if request.RequestedConfig.Interactive {
		predicateReference = cxinteraction.CurrentReference(request.Mode)
		if !storedPredicate.Equal(predicateref.PredicateRef{}) {
			if _, known := cxinteraction.RevisionOf(storedPredicate, request.Mode); !known {
				return providercandidate.ProfileCandidate{}, fmt.Errorf("%w: stored Codex predicate is not interactive", cxcontract.ErrUnsupportedProfile)
			}
			predicateReference = storedPredicate
		}
	}
	skipGitCheck := native && cxcontract.SkipsGitCheck(predicateReference, request.Mode)
	arguments, output, err := profileArguments(request, native, review, skipGitCheck)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	environment, err := cxenv.Prepare(inputs.environment, native)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	cli, err := cxruntime.ResolveExecutable(inputs.lookupScope)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	legacyEffective, err := historicalEffectiveConfig(request, environment, cli.SHA256, native)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	requirements := profileRuntimeRequirements(request, native, review, skipGitCheck)
	definition, err := providerinspection.NewRuntimeInspectionDefinition(cli, request.CanonicalCwd, environment.Values, requirements)
	if err != nil {
		return providercandidate.ProfileCandidate{}, fmt.Errorf("%w: runtime inspection: %w", cxcontract.ErrUnsupportedProfile, err)
	}
	capability, err := staticCapability(definition, native, inputs.allowStaticAdmit)
	if err != nil {
		return providercandidate.ProfileCandidate{}, err
	}
	candidate := providercandidate.ProfileCandidate{
		Directory:     request.CanonicalCwd,
		WritableRoots: slices.Clone(environment.WritableRoots),
		Inspection:    &definition,
		Finalize: func(data json.RawMessage, _ time.Time) (providerprofile.PreparedProfile, error) {
			return finalizePreparedCandidate(request, native, arguments, output, environment, cli, legacyEffective, predicateReference, providerID, review, data)
		},
	}
	if capability != "" {
		candidate.Admit = func() (providerprofile.PreparedProfile, error) {
			return buildPreparedCandidate(request, true, arguments, output, environment, cli, legacyEffective, predicateReference, providerID, review, "", cli.SHA256, capability)
		}
	}
	return candidate, nil
}

func staticCapability(definition providerinspection.InspectionDefinition, native, allowStaticAdmit bool) (string, error) {
	if !native || !allowStaticAdmit {
		return "", nil
	}
	return providerinspection.RuntimeCapabilityDigest(definition)
}

func finalizePreparedCandidate(request taskspec.TaskRecord, native bool, arguments []string, output int, environment cxenv.Profile, cli providercli.CLIInfo, legacyEffective effectivepolicy.EffectiveConfig, predicateReference predicateref.PredicateRef, providerID string, review bool, data json.RawMessage) (providerprofile.PreparedProfile, error) {
	facts, decodeErr := providerfacts.DecodeInspectionFacts(data)
	if decodeErr != nil || facts.Runtime == nil || facts.Native != nil {
		return providerprofile.PreparedProfile{}, fmt.Errorf("%w: invalid runtime inspection facts", cxcontract.ErrUnsupportedProfile)
	}
	runtime := *facts.Runtime
	if runtime.Executable != cli.Path || runtime.SHA256 != cli.SHA256 {
		return providerprofile.PreparedProfile{}, fmt.Errorf("%w: runtime executable changed during inspection", cxcontract.ErrUnsupportedProfile)
	}
	return buildPreparedCandidate(request, native, arguments, output, environment, cli, legacyEffective, predicateReference, providerID, review, runtime.Version, runtime.SHA256, "")
}

func profileArguments(request taskspec.TaskRecord, native, review, skipGitCheck bool) ([]string, int, error) {
	if review {
		return cxargs.ReviewArguments(request)
	}
	if request.RequestedConfig.Interactive {
		return []string{"app-server", "--listen", "stdio://", "--enable", "default_mode_request_user_input"}, -1, nil
	}
	return cxargs.ExecArgumentsForProfile(request, native, skipGitCheck)
}

func historicalEffectiveConfig(request taskspec.TaskRecord, environment cxenv.Profile, runtimeSHA256 string, native bool) (effectivepolicy.EffectiveConfig, error) {
	if native {
		return effectivepolicy.EffectiveConfig{}, nil
	}
	return cxpolicy.EffectivePolicy(request, environment, time.Now(), cxmanaged.Sources, runtimeSHA256)
}

func profileRuntimeRequirements(request taskspec.TaskRecord, native, review, skipGitCheck bool) providercontract.RuntimeCapability {
	if review {
		return cxruntime.ReviewRuntimeRequirementsForRequest(request)
	}
	if request.RequestedConfig.Interactive {
		return providercontract.RuntimeCapability{HelpArgs: []string{"app-server"}, RequiredFlags: []string{"--listen", "--enable"}}
	}
	if native {
		return cxruntime.RuntimeRequirementsForRequest(request, cxruntime.NativeRuntimeRequirements(skipGitCheck))
	}
	return cxruntime.RuntimeRequirementsForRequest(request, cxruntime.LegacyRuntimeRequirements())
}

func buildPreparedCandidate(request taskspec.TaskRecord, native bool, arguments []string, output int, environment cxenv.Profile, cli providercli.CLIInfo, legacyEffective effectivepolicy.EffectiveConfig, predicateReference predicateref.PredicateRef, providerID string, review bool, observedVersion, runtimeSHA256, preflightSHA256 string) (providerprofile.PreparedProfile, error) {
	effective, err := finalizedEffectiveConfig(request, native, environment, legacyEffective, runtimeSHA256)
	if err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	plan := execution.Plan{
		Executable: cli.Path, ExecutableSHA256: cli.SHA256, Arguments: slices.Clone(arguments), Directory: request.CanonicalCwd,
		Environment: slices.Clone(environment.Values), Predicate: predicateReference,
		OutputWriterContract: cxcontract.OutputWriterContract,
	}
	if output >= 0 {
		plan.OutputArtifacts = []launchfiles.OutputArtifact{{Name: cxcontract.OutputName, ArgumentIndex: output}}
	}
	if review {
		plan.OutputWriterContract = ""
	}
	prepared := providerprofile.PreparedProfile{
		Plan:                   plan,
		ObservedVersion:        observedVersion,
		RuntimePreflightSHA256: preflightSHA256,
		Effective:              effectivepolicy.CloneEffectiveConfig(effective), WritableRoots: slices.Clone(environment.WritableRoots),
		Identity: func(expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.IdentityObserver, error) {
			return cxidentity.ForProvider(providerID, request.TaskID, expected, record)
		},
	}
	if request.RequestedConfig.Interactive && !review {
		prepared.Plan.OutputArtifacts = nil
		prepared.Plan.OutputWriterContract = ""
		prepared.Identity = nil
		revision, known := cxinteraction.RevisionOf(predicateReference, request.Mode)
		if !known {
			return providerprofile.PreparedProfile{}, fmt.Errorf("%w: Codex predicate is not interactive", cxcontract.ErrUnsupportedProfile)
		}
		prepared.Interaction = func(expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error) {
			return cxinteraction.NewProtocol(request, expected, record, revision, taskdirectory.Matcher(request.CanonicalCwd))
		}
	}
	if err := prepared.ValidateAdmission(request); err != nil {
		return providerprofile.PreparedProfile{}, err
	}
	return prepared, nil
}

func finalizedEffectiveConfig(request taskspec.TaskRecord, native bool, environment cxenv.Profile, legacyEffective effectivepolicy.EffectiveConfig, runtimeSHA256 string) (effectivepolicy.EffectiveConfig, error) {
	if native {
		return providernative.NativeEffectiveConfig(request, environment.WritableRoots, runtimeSHA256, "never")
	}
	return legacyEffective, nil
}

func profilePredicateReference(mode string, stored predicateref.PredicateRef, providerID string) predicateref.PredicateRef {
	if !stored.Equal(predicateref.PredicateRef{}) {
		return stored
	}
	if providerID == cxcontract.ReviewProvider {
		return cxcontract.ReviewReference()
	}
	return cxcontract.ReferenceForMode(mode)
}
