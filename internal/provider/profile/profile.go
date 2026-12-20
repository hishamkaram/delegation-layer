package profile

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"

	"github.com/hishamkaram/delegation-layer/internal/execution"
	exectransport "github.com/hishamkaram/delegation-layer/internal/execution/transport"
	"github.com/hishamkaram/delegation-layer/internal/provider/contract"
	providerpermission "github.com/hishamkaram/delegation-layer/internal/provider/permission"
	providerruntime "github.com/hishamkaram/delegation-layer/internal/provider/runtime"
	taskdigest "github.com/hishamkaram/delegation-layer/internal/task/digest"
	effectivepolicy "github.com/hishamkaram/delegation-layer/internal/task/effective"
	taskinteraction "github.com/hishamkaram/delegation-layer/internal/task/interaction"
	"github.com/hishamkaram/delegation-layer/internal/task/launchfiles"
	"github.com/hishamkaram/delegation-layer/internal/task/launchstamp"
	taskmeta "github.com/hishamkaram/delegation-layer/internal/task/metarecord"
	"github.com/hishamkaram/delegation-layer/internal/task/predicateref"
	taskfault "github.com/hishamkaram/delegation-layer/internal/task/recordfault"
	tasksession "github.com/hishamkaram/delegation-layer/internal/task/session"
	taskspec "github.com/hishamkaram/delegation-layer/internal/task/spec"
)

// PreparedProfile is the immutable, provider-produced execution input. It
// carries no process, pipe, stop, capture, sealing, collection, or publication
// authority. The app runner owns those lifetimes after preparation returns.
type PreparedProfile struct {
	Interaction func(tasksession.SessionExpectation, func(tasksession.SessionIdentity) error) (exectransport.InteractionProtocol, error)
	// Protocol is the optional machine-protocol factory for a non-interactive
	// task. It only translates the native protocol; it is never combined with
	// Interaction or Identity. See exectransport.ValidateProtocolSelection.
	Protocol        func(tasksession.SessionExpectation, func(tasksession.SessionIdentity) error) (exectransport.Protocol, error)
	Plan            execution.Plan
	ObservedVersion string
	// RuntimePreflightSHA256 names the immutable capability contract still to
	// be checked. It is empty only after finalization from observed facts.
	RuntimePreflightSHA256 string
	Effective              effectivepolicy.EffectiveConfig
	Identity               func(tasksession.SessionExpectation, func(tasksession.SessionIdentity) error) (exectransport.IdentityObserver, error)
	// WritableRoots includes provider runtime, temporary, and cache roots.
	// Native resolvers must include this canonical list in Effective.Digest.
	WritableRoots []string
}

// ValidateStatePlacement rejects state that overlaps any provider-writable
// tree. It runs before admission and again in the runner after policy refresh.
func (p PreparedProfile) ValidateStatePlacement(root string) error {
	roots := append([]string{p.Plan.Directory}, p.WritableRoots...)
	return providerruntime.ValidateStatePlacement(root, roots)
}

// Validate checks the provider-produced profile against the requested task.
// It validates shape and identity only; the caller remains responsible for
// process admission and launch. A cleared preflight marker is the completion
// signal; ObservedVersion is an optional diagnostic and never a readiness
// marker.
func (p PreparedProfile) Validate(request taskspec.TaskRecord) error {
	if p.RuntimePreflightSHA256 != "" || p.Plan.RuntimePreflightSHA256 != "" {
		return errors.New("profile requires a completed runtime preflight")
	}
	return p.validateShape(request)
}

// ValidateAdmission validates static admission without claiming an observed
// version. Finalized profiles retain the strict Validate contract.
func (p PreparedProfile) ValidateAdmission(request taskspec.TaskRecord) error {
	if p.RuntimePreflightSHA256 == "" {
		return p.Validate(request)
	}
	if taskdigest.ValidateSHA256(p.RuntimePreflightSHA256) != nil || p.ObservedVersion != "" ||
		p.Plan.ProviderRuntime != (launchstamp.ProviderRuntimeIdentity{}) || contract.ValidateOptionalExecutableSHA256(p.Plan.ExecutableSHA256) != nil ||
		(p.Plan.RuntimePreflightSHA256 != "" && p.Plan.RuntimePreflightSHA256 != p.RuntimePreflightSHA256) || p.Plan.Environment == nil {
		return taskfault.ErrIdentityMismatch
	}
	return p.validateShape(request)
}

func (p PreparedProfile) validateShape(request taskspec.TaskRecord) error {
	if err := p.validateProtocolSelection(request.RequestedConfig.Interactive); err != nil {
		return err
	}
	if err := validatePlanBindings(p.Plan); err != nil {
		return err
	}
	if !filepath.IsAbs(p.Plan.Executable) {
		return errors.New("profile must resolve an absolute executable")
	}
	if p.Plan.Directory != request.CanonicalCwd || p.Plan.Predicate.Adapter != request.Provider || p.Plan.Predicate.Mode != request.Mode {
		return taskfault.ErrIdentityMismatch
	}
	if err := predicateref.ValidatePredicateRef(p.Plan.Predicate); err != nil {
		return err
	}
	if p.Effective.Containment == "" || p.Effective.Approval == "" {
		return errors.New("profile must declare effective containment and approval")
	}
	if err := effectivepolicy.ValidateEffectiveConfig(p.Effective); err != nil {
		return err
	}
	if p.Effective.Policy != nil && (p.Effective.Policy.Workspace != request.CanonicalCwd || !slices.Equal(p.WritableRoots, p.Effective.Policy.WritableRoots)) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

// validateProtocolSelection applies the canonical execution selection table to
// the profile's factories. A machine Protocol is refused beside an Identity
// factory, as execution refuses the pair; a user Interaction keeps its
// historical precedence over Identity.
func (p PreparedProfile) validateProtocolSelection(interactive bool) error {
	if exectransport.ValidateProtocolSelection(interactive, p.Protocol != nil, p.Interaction != nil) != nil || (p.Protocol != nil && p.Identity != nil) {
		return providerpermission.ErrUnsupportedOption
	}
	return nil
}

// errProtocolFactoryEmpty reports a configured factory that produced no
// protocol. It never falls back to finite input.
var errProtocolFactoryEmpty = fmt.Errorf("%w: configured protocol factory returned no protocol", taskinteraction.ErrInteractionUnavailable)

// OpenProtocol invokes the one configured native protocol factory with the
// caller's canonical session expectation and identity recorder. A profile with
// no factory selects finite input and returns two nil values. A factory error,
// an untyped nil or a typed nil is refused, never replaced by finite input. The
// raw returned interface is passed through so optional record methods stay
// visible to the execution core. Only the app runner calls it, after admission.
func (p PreparedProfile) OpenProtocol(expected tasksession.SessionExpectation, record func(tasksession.SessionIdentity) error) (exectransport.Protocol, exectransport.InteractionProtocol, error) {
	switch {
	case p.Interaction != nil:
		interaction, err := p.Interaction(expected, record)
		if err != nil {
			return nil, nil, err
		}
		if isNilProtocol(interaction) {
			return nil, nil, errProtocolFactoryEmpty
		}
		return nil, interaction, nil
	case p.Protocol != nil:
		protocol, err := p.Protocol(expected, record)
		if err != nil {
			return nil, nil, err
		}
		if isNilProtocol(protocol) {
			return nil, nil, errProtocolFactoryEmpty
		}
		return protocol, nil, nil
	default:
		return nil, nil, nil
	}
}

// nilableKinds are the reflect kinds whose zero value can sit in a non-nil
// interface; reflect.Value.IsNil panics for every other kind.
var nilableKinds = []reflect.Kind{reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice}

// isNilProtocol reports an untyped or typed-nil protocol. The generic
// parameter lets reflect inspect either interface without a type assertion.
func isNilProtocol[P exectransport.Protocol](protocol P) bool {
	value := reflect.ValueOf(protocol)
	if !value.IsValid() {
		return true
	}
	return slices.Contains(nilableKinds, value.Kind()) && value.IsNil()
}

// Matches checks a freshly prepared profile against immutable admitted
// metadata. It retains the original executable, version, and effective
// configuration identity checks for callers that have not performed a fresh
// runtime capability probe.
func (p PreparedProfile) Matches(request taskspec.TaskRecord, meta taskmeta.MetaRecord) error {
	return p.matches(request, meta, false)
}

// MatchesWithRuntimeRefresh checks a profile after the caller has performed
// the current supervised runtime capability probe. Provider executable path,
// reported version, and runtime-derived policy identity may change; the task
// policy, workspace, predicate, writable roots, and artifact declarations
// remain immutable.
func (p PreparedProfile) MatchesWithRuntimeRefresh(request taskspec.TaskRecord, meta taskmeta.MetaRecord) error {
	if p.RuntimePreflightSHA256 != "" {
		return taskfault.ErrIdentityMismatch
	}
	return p.matches(request, meta, true)
}

// MatchesPendingRuntimeRefresh reconstructs a pending task after executable
// replacement while preserving its required capability and immutable policy.
// It cannot satisfy launch validation; this task still needs fresh preflight.
func (p PreparedProfile) MatchesPendingRuntimeRefresh(request taskspec.TaskRecord, meta taskmeta.MetaRecord) error {
	if p.RuntimePreflightSHA256 == "" || p.RuntimePreflightSHA256 != meta.RuntimePreflightSHA256 {
		return taskfault.ErrIdentityMismatch
	}
	return p.matches(request, meta, true)
}

func (p PreparedProfile) matches(request taskspec.TaskRecord, meta taskmeta.MetaRecord, allowRuntimeRefresh bool) error {
	validate := p.Validate
	if p.RuntimePreflightSHA256 != "" || (!allowRuntimeRefresh && meta.RuntimePreflightSHA256 != "") {
		if p.RuntimePreflightSHA256 != meta.RuntimePreflightSHA256 {
			return taskfault.ErrIdentityMismatch
		}
		validate = p.ValidateAdmission
	}
	if err := validate(request); err != nil {
		return err
	}
	if allowRuntimeRefresh && meta.Environment == nil && !meta.EnvironmentRecorded {
		// A legacy record without its original launch environment cannot prove
		// that a refreshed runtime was inspected under the same inputs. Keep
		// legacy replay available through Matches, but fail closed at the fresh
		// runtime boundary. A fresh record may intentionally have an empty
		// environment; EnvironmentRecorded preserves that fact after JSON
		// omitempty removes the empty slice.
		return taskfault.ErrIdentityMismatch
	}
	inputs, err := launchfiles.NormalizeInputFiles(p.Plan.InputFiles)
	if err != nil {
		return err
	}
	outputs, err := launchfiles.NormalizeOutputArtifacts(p.Plan.OutputArtifacts)
	if err != nil {
		return err
	}
	if !profileMatchesAdmittedContract(p, meta, inputs, outputs, allowRuntimeRefresh) {
		return taskfault.ErrIdentityMismatch
	}
	return nil
}

func profileMatchesAdmittedContract(profile PreparedProfile, meta taskmeta.MetaRecord, inputs []launchfiles.InputFile, outputs []launchfiles.OutputArtifact, allowRuntimeRefresh bool) bool {
	if !allowRuntimeRefresh && (profile.Plan.Executable != meta.ProviderExecutable || profile.ObservedVersion != meta.ProviderVersion) {
		return false
	}
	effectiveMatches := effectiveConfigMatches(profile, meta)
	if allowRuntimeRefresh {
		effectiveMatches = effectiveConfigMatchesAfterRuntimeRefresh(profile, meta)
	}
	return environmentMatches(profile, meta) && effectiveMatches &&
		profile.Plan.Predicate.Equal(meta.Predicate) && launchfiles.CompareInputFiles(inputs, meta.InputFiles) &&
		launchfiles.CompareOutputArtifacts(outputs, meta.OutputArtifacts) && profile.Plan.OutputWriterContract == meta.OutputWriterContract
}

func environmentMatches(profile PreparedProfile, meta taskmeta.MetaRecord) bool {
	if meta.Environment == nil && !meta.EnvironmentRecorded {
		return true
	}
	return slices.Equal(profile.Plan.Environment, meta.Environment)
}

func effectiveConfigMatches(profile PreparedProfile, meta taskmeta.MetaRecord) bool {
	if meta.Environment == nil && !meta.EnvironmentRecorded {
		if meta.EffectiveConfig.Policy == nil || profile.Effective.Policy == nil {
			return effectivepolicy.CompareEffectiveConfigs(profile.Effective, meta.EffectiveConfig)
		}
		// The original record did not retain the launch environment, so its
		// environment-derived policy digest cannot be reconstructed. Persisted
		// writable roots remain authoritative and are compared here so a changed
		// runtime or cache placement cannot broaden the launch policy.
		return profile.Effective.Containment == meta.Containment && profile.Effective.Approval == meta.Approval &&
			profile.Effective.Policy.ProfileRevision == meta.EffectiveConfig.Policy.ProfileRevision &&
			profile.Effective.Policy.RuntimeSHA256 == meta.EffectiveConfig.Policy.RuntimeSHA256 &&
			profile.Effective.Policy.Workspace == meta.EffectiveConfig.Policy.Workspace &&
			slices.Equal(profile.Effective.Policy.WritableRoots, meta.EffectiveConfig.Policy.WritableRoots) &&
			slices.Equal(profile.Effective.Policy.Sources, meta.EffectiveConfig.Policy.Sources)
	}
	return effectivepolicy.CompareEffectiveConfigs(profile.Effective, meta.EffectiveConfig)
}

func effectiveConfigMatchesAfterRuntimeRefresh(profile PreparedProfile, meta taskmeta.MetaRecord) bool {
	return effectivepolicy.CompareEffectiveConfigContract(profile.Effective, meta.EffectiveConfig)
}

func validatePlanBindings(plan execution.Plan) error {
	if err := launchfiles.ValidateInputOutputBindings(plan.InputFiles, plan.OutputArtifacts); err != nil {
		return err
	}
	if err := launchfiles.ValidateOutputArtifacts(plan.OutputArtifacts, plan.OutputWriterContract); err != nil {
		return err
	}
	for _, file := range plan.InputFiles {
		if file.ArgumentIndex >= len(plan.Arguments) {
			return fmt.Errorf("input file %q argument index %d is outside argv", file.Name, file.ArgumentIndex)
		}
		if plan.Arguments[file.ArgumentIndex] != "" {
			return fmt.Errorf("input file %q argument slot %d must be empty", file.Name, file.ArgumentIndex)
		}
	}
	for _, artifact := range plan.OutputArtifacts {
		if artifact.ArgumentIndex >= len(plan.Arguments) {
			return fmt.Errorf("output artifact %q argument index %d is outside argv", artifact.Name, artifact.ArgumentIndex)
		}
		if plan.Arguments[artifact.ArgumentIndex] != "" {
			return fmt.Errorf("output artifact %q argument slot %d must be empty", artifact.Name, artifact.ArgumentIndex)
		}
	}
	return nil
}

// PrepareProfile is the narrow preparation function accepted by the app and
// by hermetic acceptance compositions. It returns a complete profile, including
// its hermetic launch environment; environment-aware preparation uses
// PrepareCandidate instead.
type PrepareProfile func(taskspec.TaskRecord) (PreparedProfile, error)
