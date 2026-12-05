package provider

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/hishamkaram/delegation-layer/internal/config"
	"github.com/hishamkaram/delegation-layer/internal/predicate"
	"github.com/hishamkaram/delegation-layer/internal/task"
)

// Catalog is an immutable snapshot of the explicit registrations supplied by
// a composition root. The maps and slices are private so callers cannot alter
// registration or interpreter selection after construction.
type Catalog struct {
	entries     []Registration
	byID        map[string]int
	registry    predicate.Registry
	initialized bool
}

// NewCatalog validates and snapshots one production registration list. IDs and
// exact predicate references are unique across the complete list, including
// historical-only entries.
func NewCatalog(registrations ...Registration) (Catalog, error) {
	entries := make([]Registration, 0, len(registrations))
	byID := make(map[string]int, len(registrations))
	allInterpreters := make([]predicate.Interpreter, 0)
	seenRefs := make(map[string]struct{})

	for _, supplied := range registrations {
		registration, err := normalizeRegistration(supplied)
		if err != nil {
			return Catalog{}, err
		}
		if _, exists := byID[registration.Description.ID]; exists {
			return Catalog{}, fmt.Errorf("%w: %s", ErrDuplicateProvider, registration.Description.ID)
		}
		interpreters, err := validateInterpreters(registration, seenRefs)
		if err != nil {
			return Catalog{}, err
		}
		allInterpreters = append(allInterpreters, interpreters...)
		byID[registration.Description.ID] = len(entries)
		entries = append(entries, registration)
	}

	slices.SortFunc(entries, func(left, right Registration) int {
		return strings.Compare(left.Description.ID, right.Description.ID)
	})
	byID = make(map[string]int, len(entries))
	for index := range entries {
		byID[entries[index].Description.ID] = index
	}
	registry, err := predicate.New(allInterpreters...)
	if err != nil {
		return Catalog{}, fmt.Errorf("building provider predicate registry: %w", err)
	}
	return Catalog{entries: entries, byID: byID, registry: registry, initialized: true}, nil
}

func normalizeRegistration(supplied Registration) (Registration, error) {
	registration := supplied
	if registration.Description.Continuation == "" {
		// Empty is the historical zero value for registrations created before
		// continuation metadata was added. Preserve the legacy capability when
		// the registration already advertised continuation support.
		if slices.Contains(registration.Description.SupportedOptions, OptionContinuation) {
			registration.Description.Continuation = ContinuationNative
		} else {
			registration.Description.Continuation = ContinuationUnsupported
		}
	}
	if err := validateDescription(registration.Description); err != nil {
		return Registration{}, err
	}
	if registration.Description.Discoverable && registration.Prepare == nil {
		return Registration{}, fmt.Errorf("%w: discoverable provider %s has no preparation", ErrInvalidDescriptor, registration.Description.ID)
	}
	if registration.Prepare != nil && !registration.Description.Discoverable {
		return Registration{}, fmt.Errorf("%w: launchable provider %s must be discoverable", ErrInvalidDescriptor, registration.Description.ID)
	}
	if registration.Prepare != nil && len(registration.Interpreters) == 0 {
		return Registration{}, fmt.Errorf("%w: provider %s has no interpreter", ErrInvalidDescriptor, registration.Description.ID)
	}
	registration.Description.RequiredOptions = slices.Clone(registration.Description.RequiredOptions)
	slices.Sort(registration.Description.RequiredOptions)
	registration.Description.SupportedOptions = slices.Clone(registration.Description.SupportedOptions)
	slices.Sort(registration.Description.SupportedOptions)
	registration.Description.Interaction.SupportedModes = slices.Clone(registration.Description.Interaction.SupportedModes)
	registration.Description.SupportedModes = slices.Clone(registration.Description.SupportedModes)
	slices.Sort(registration.Description.SupportedModes)
	registration.Description.Runtime.VersionArgs = slices.Clone(registration.Description.Runtime.VersionArgs)
	registration.Description.Runtime.HelpArgs = slices.Clone(registration.Description.Runtime.HelpArgs)
	registration.Description.Runtime.RequiredFlags = slices.Clone(registration.Description.Runtime.RequiredFlags)
	slices.Sort(registration.Description.Runtime.RequiredFlags)
	registration.Interpreters = slices.Clone(registration.Interpreters)
	return registration, nil
}

func validateDescription(description Description) error {
	if err := config.ValidateProvider(description.ID); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidDescriptor, err)
	}
	if err := validateRequiredOptions(description); err != nil {
		return err
	}
	if err := validateOptions(description.SupportedOptions); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidDescriptor, err)
	}
	if err := validateModes(description.SupportedModes); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidDescriptor, err)
	}
	if err := validateInteractionCapability(description); err != nil {
		return err
	}
	if err := validateReadOnlyCapability(description); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidDescriptor, err)
	}
	if !validContinuationMode(description.Continuation) {
		return fmt.Errorf("%w: provider %s has invalid continuation mode %q", ErrInvalidDescriptor, description.ID, description.Continuation)
	}
	if description.Continuation == ContinuationCheckpoint {
		return fmt.Errorf("%w: provider %s advertises unsupported checkpoint continuation", ErrInvalidDescriptor, description.ID)
	}
	continuationOption := slices.Contains(description.SupportedOptions, OptionContinuation)
	if continuationOption != (description.Continuation == ContinuationNative) {
		return fmt.Errorf("%w: provider %s has inconsistent continuation metadata", ErrInvalidDescriptor, description.ID)
	}
	if err := validateRuntimeCapability(description.Runtime); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidDescriptor, err)
	}
	return validateDiscoverable(description)
}

func validateDiscoverable(description Description) error {
	if !description.Discoverable {
		return nil
	}
	if len(description.SupportedModes) == 0 {
		return fmt.Errorf("%w: discoverable provider %s has no supported mode", ErrInvalidDescriptor, description.ID)
	}
	// Help arguments name an inspectable command invocation; version arguments
	// alone prove no native capability and never suffice.
	if len(description.Runtime.RequiredFlags) == 0 && len(description.Runtime.HelpArgs) == 0 {
		return fmt.Errorf("%w: discoverable provider %s has no runtime help command or flag requirements", ErrInvalidDescriptor, description.ID)
	}
	return nil
}

func validateReadOnlyCapability(description Description) error {
	if !description.Discoverable {
		return nil
	}
	readOnlyMode := slices.Contains(description.SupportedModes, config.ModeReadOnly)
	metadata := description.ReadOnly
	if !readOnlyMode {
		if metadata.Supported || metadata.Mechanism != "" || metadata.Containment != "" {
			return fmt.Errorf("provider %s has read-only metadata without read-only mode", description.ID)
		}
		return nil
	}
	if !metadata.Supported {
		return fmt.Errorf("provider %s advertises read-only mode without read-only capability", description.ID)
	}
	if !validReadOnlyMechanism(metadata.Mechanism) {
		return fmt.Errorf("provider %s has invalid read-only mechanism %q", description.ID, metadata.Mechanism)
	}
	if metadata.Containment != ReadOnlyProviderOwned {
		return fmt.Errorf("provider %s has invalid read-only containment %q", description.ID, metadata.Containment)
	}
	return nil
}

func validReadOnlyMechanism(mechanism ReadOnlyMechanism) bool {
	switch mechanism {
	case ReadOnlyNativePlan, ReadOnlyNativeSandbox, ReadOnlyToolAllowlist:
		return true
	default:
		return false
	}
}

func validContinuationMode(mode ContinuationMode) bool {
	switch mode {
	case ContinuationNative, ContinuationCheckpoint, ContinuationUnsupported:
		return true
	default:
		return false
	}
}

func validateInterpreters(registration Registration, seenRefs map[string]struct{}) ([]predicate.Interpreter, error) {
	for _, interpreter := range registration.Interpreters {
		if isNilInterpreter(interpreter) {
			return nil, fmt.Errorf("%w: provider %s has a nil interpreter", ErrInvalidDescriptor, registration.Description.ID)
		}
		ref := interpreter.Reference()
		if err := task.ValidatePredicateRef(ref); err != nil {
			return nil, fmt.Errorf("%w: provider %s predicate: %w", ErrInvalidDescriptor, registration.Description.ID, err)
		}
		if ref.Adapter != registration.Description.ID {
			return nil, fmt.Errorf("%w: predicate adapter does not match %s", ErrInvalidDescriptor, registration.Description.ID)
		}
		key := predicateKey(ref)
		if _, exists := seenRefs[key]; exists {
			return nil, fmt.Errorf("%w: %s/%s/%s", ErrDuplicatePredicate, ref.Adapter, ref.Mode, ref.Version)
		}
		seenRefs[key] = struct{}{}
	}
	return registration.Interpreters, nil
}

func validateRequiredOptions(description Description) error {
	if err := validateOptions(description.RequiredOptions); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidDescriptor, err)
	}
	for _, option := range description.RequiredOptions {
		if !slices.Contains(description.SupportedOptions, option) {
			return fmt.Errorf("%w: required option %s is not supported", ErrInvalidDescriptor, option)
		}
	}
	return nil
}

func validateOptions(options []string) error {
	seenOptions := make(map[string]struct{}, len(options))
	for _, option := range options {
		if !validOption(option) {
			return fmt.Errorf("unsupported request option %q", option)
		}
		if _, exists := seenOptions[option]; exists {
			return fmt.Errorf("duplicate request option %q", option)
		}
		seenOptions[option] = struct{}{}
	}
	return nil
}

func validateModes(modes []string) error {
	seen := make(map[string]struct{}, len(modes))
	for _, mode := range modes {
		if err := config.ValidateMode(mode); err != nil {
			return err
		}
		if _, exists := seen[mode]; exists {
			return fmt.Errorf("duplicate supported mode %q", mode)
		}
		seen[mode] = struct{}{}
	}
	return nil
}

func validateRuntimeCapability(capability RuntimeCapability) error {
	seenVersionArgs := make(map[string]struct{}, len(capability.VersionArgs))
	for _, arg := range capability.VersionArgs {
		if arg == "" || strings.ContainsAny(arg, "\x00 \t\r\n") {
			return fmt.Errorf("invalid runtime version argument %q", arg)
		}
		if _, exists := seenVersionArgs[arg]; exists {
			return fmt.Errorf("duplicate runtime version argument %q", arg)
		}
		seenVersionArgs[arg] = struct{}{}
	}
	seenHelpArgs := make(map[string]struct{}, len(capability.HelpArgs))
	for _, arg := range capability.HelpArgs {
		if arg == "" || strings.ContainsAny(arg, "\x00 \t\r\n") {
			return fmt.Errorf("invalid runtime help argument %q", arg)
		}
		if _, exists := seenHelpArgs[arg]; exists {
			return fmt.Errorf("duplicate runtime help argument %q", arg)
		}
		seenHelpArgs[arg] = struct{}{}
	}
	seenFlags := make(map[string]struct{}, len(capability.RequiredFlags))
	for _, flag := range capability.RequiredFlags {
		if flag == "" || !strings.HasPrefix(flag, "-") || strings.ContainsAny(flag, "\x00 \t\r\n") {
			return fmt.Errorf("invalid required runtime flag %q", flag)
		}
		if _, exists := seenFlags[flag]; exists {
			return fmt.Errorf("duplicate required runtime flag %q", flag)
		}
		seenFlags[flag] = struct{}{}
	}
	return nil
}

func validOption(option string) bool {
	switch option {
	case OptionContinuation, OptionEffort, OptionModel, OptionNativeTimeout, OptionInteractive, OptionReviewTarget:
		return true
	default:
		return false
	}
}

func predicateKey(ref task.PredicateRef) string {
	return strings.Join([]string{ref.Adapter, ref.Mode, ref.Version, ref.SHA256}, "\x00")
}

func isNilInterpreter(interpreter predicate.Interpreter) bool {
	value := reflect.ValueOf(interpreter)
	if !value.IsValid() {
		return true
	}
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return value.IsNil()
	case reflect.Invalid, reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr, reflect.Float32, reflect.Float64,
		reflect.Complex64, reflect.Complex128, reflect.Array, reflect.String, reflect.Struct, reflect.UnsafePointer:
		return false
	}
	panic("unreachable reflect.Kind")
}

// IsZero reports whether c has not been constructed by NewCatalog.
func (c Catalog) IsZero() bool { return !c.initialized }

// Lookup returns a defensive copy of one registration by its structural ID.
func (c Catalog) Lookup(id string) (Registration, error) {
	if err := config.ValidateProvider(id); err != nil {
		return Registration{}, err
	}
	index, ok := c.byID[id]
	if !ok {
		return Registration{}, fmt.Errorf("%w: %w: %s", ErrProfileUnavailable, config.ErrUnsupportedProvider, id)
	}
	return cloneRegistration(c.entries[index]), nil
}

func cloneRegistration(registration Registration) Registration {
	registration.Description.RequiredOptions = slices.Clone(registration.Description.RequiredOptions)
	slices.Sort(registration.Description.RequiredOptions)
	registration.Description.SupportedOptions = slices.Clone(registration.Description.SupportedOptions)
	registration.Description.Interaction.SupportedModes = slices.Clone(registration.Description.Interaction.SupportedModes)
	registration.Description.SupportedModes = slices.Clone(registration.Description.SupportedModes)
	registration.Description.Runtime.VersionArgs = slices.Clone(registration.Description.Runtime.VersionArgs)
	registration.Description.Runtime.HelpArgs = slices.Clone(registration.Description.Runtime.HelpArgs)
	registration.Description.Runtime.RequiredFlags = slices.Clone(registration.Description.Runtime.RequiredFlags)
	registration.Interpreters = slices.Clone(registration.Interpreters)
	return registration
}

// Descriptions returns discoverable metadata in deterministic provider-ID
// order. No executable, policy, authentication, supervisor, or filesystem
// probe occurs while producing this snapshot.
func (c Catalog) Descriptions() []Description {
	if c.IsZero() {
		return nil
	}
	result := make([]Description, 0, len(c.entries))
	for _, registration := range c.entries {
		if registration.Description.Discoverable {
			result = append(result, cloneRegistration(registration).Description)
		}
	}
	return result
}

// Registry returns the immutable predicate registry, including historical
// registrations that are intentionally omitted from discovery.
func (c Catalog) Registry() predicate.Registry { return c.registry }

// ValidateContinuation checks shared identity and any adapter-specific
// exact-session constraints before lifecycle recovery can release a
// predecessor session. The prepared predecessor record supplies the sealed
// adapter contract that governed its original launch.
func (c Catalog) ValidateContinuation(predecessor task.TaskRecord, predecessorMeta task.MetaRecord, successor task.TaskRecord) error {
	if predecessor.Provider != successor.Provider || predecessor.Mode != successor.Mode {
		return task.ErrIdentityMismatch
	}
	registration, err := c.Lookup(successor.Provider)
	if err != nil {
		return err
	}
	if registration.ValidateContinuation == nil {
		return nil
	}
	return registration.ValidateContinuation(predecessor, predecessorMeta, successor)
}

// ValidateRequest checks provider capabilities before any preparation or
// supervisor admission. Structural task validation remains in config/task.
func (c Catalog) ValidateRequest(request task.TaskRecord) error {
	if err := config.ValidateProvider(request.Provider); err != nil {
		return err
	}
	registration, err := c.Lookup(request.Provider)
	if err != nil {
		return err
	}
	if registration.Prepare == nil {
		return fmt.Errorf("%w: %s has no launch profile", ErrProfileUnavailable, request.Provider)
	}
	if request.Mode == "" || request.RequestedConfig.Permission == "" || request.Mode != request.RequestedConfig.Permission {
		return task.ErrIdentityMismatch
	}
	if err = config.ValidateMode(request.Mode); err != nil {
		return err
	}
	if !slices.Contains(registration.Description.SupportedModes, request.Mode) {
		return unsupportedPermission(request.Provider, request.Mode, registration.Description.SupportedModes)
	}
	if !utf8.ValidString(request.CanonicalCwd) && (!registration.Description.ByteCwd || request.RequestedConfig.Interactive) {
		return fmt.Errorf("%w: selected provider protocol requires UTF-8 cwd", ErrUnsupportedCwdEncoding)
	}
	if request.RequestedConfig.Interactive && !slices.Contains(registration.Description.Interaction.SupportedModes, request.Mode) {
		return fmt.Errorf("%w: interaction unavailable for permission mode %s", ErrUnsupportedOption, request.Mode)
	}
	return validateRequestOptions(request, registration.Description)
}

func validateRequestOptions(request task.TaskRecord, description Description) error {
	options := []struct {
		name    string
		present bool
	}{
		{name: OptionContinuation, present: request.PriorSession != nil},
		{name: OptionInteractive, present: request.RequestedConfig.Interactive},
		// The explicit default is a provider-default selection, so it does not
		// request an effort override and must retain compatibility with agy's
		// existing persisted request representation.
		{name: OptionEffort, present: request.RequestedConfig.Effort != "" && request.RequestedConfig.Effort != "default"},
		{name: OptionModel, present: request.RequestedConfig.Model != ""},
		{name: OptionNativeTimeout, present: request.RequestedConfig.NativeTimeout != ""},
		{name: OptionReviewTarget, present: request.RequestedConfig.ReviewTarget != nil},
	}
	for _, option := range options {
		if !option.present && slices.Contains(description.RequiredOptions, option.name) {
			return fmt.Errorf("%w: %s requires --%s", ErrUnsupportedOption, request.Provider, option.name)
		}
		if option.present && !slices.Contains(description.SupportedOptions, option.name) {
			return fmt.Errorf("%w: %s does not support %s", ErrUnsupportedOption, request.Provider, option.name)
		}
	}
	return nil
}

// Candidate validates capabilities and obtains static preparation inputs. Its
// finalizer retains artifact and effective-profile checks after inspection.
func (c Catalog) Candidate(request task.TaskRecord, environment []string) (ProfileCandidate, error) {
	return c.candidate(request, environment, func(registration Registration, environment []string) (ProfileCandidate, error) {
		return registration.Prepare(request, environment)
	})
}

// ExistingCandidate reconstructs a profile for an already admitted task. A
// provider may use this boundary to retain a historical preparation contract;
// new admission remains on Candidate or SuccessorCandidate.
func (c Catalog) ExistingCandidate(request task.TaskRecord, meta task.MetaRecord, environment []string) (ProfileCandidate, error) {
	return c.candidate(request, environment, func(registration Registration, environment []string) (ProfileCandidate, error) {
		return prepareRecorded(registration, request, meta, environment)
	})
}

// SuccessorCandidate prepares a new exact-session continuation task. The
// predecessor's immutable record decides only compatibility and eligibility;
// the environment argument is the successor's own launch scope, from which a
// production PrepareSuccessor hook takes the filtered launch values, writable
// roots, and capability inspection. The hook may also select the current
// compatible output interpreter for the new task. A registration without the
// hook, such as a custom or historical one, is prepared as by ExistingCandidate
// and keeps that path's recorded environment rules. The predecessor record is
// never modified.
func (c Catalog) SuccessorCandidate(request task.TaskRecord, predecessorMeta task.MetaRecord, environment []string) (ProfileCandidate, error) {
	return c.candidate(request, environment, func(registration Registration, environment []string) (ProfileCandidate, error) {
		if registration.PrepareSuccessor != nil {
			return registration.PrepareSuccessor(request, predecessorMeta, environment)
		}
		return prepareRecorded(registration, request, predecessorMeta, environment)
	})
}

// prepareRecorded reconstructs the recorded preparation contract: the
// provider's PrepareExisting hook, or its current Prepare when it has none.
func prepareRecorded(registration Registration, request task.TaskRecord, meta task.MetaRecord, environment []string) (ProfileCandidate, error) {
	if registration.PrepareExisting != nil {
		return registration.PrepareExisting(request, meta, environment)
	}
	return registration.Prepare(request, environment)
}

// candidatePreparer selects the provider preparation operation for one
// registration. Every operation shares the validation and binding below.
type candidatePreparer func(Registration, []string) (ProfileCandidate, error)

// candidate requires the caller's captured launch environment. Nil means the
// composition never captured one; it fails instead of reading the process
// environment. A nonnil empty environment is an explicit selection. The
// provider receives an independent copy, so its preparation cannot change the
// caller's snapshot.
func (c Catalog) candidate(request task.TaskRecord, environment []string, prepare candidatePreparer) (ProfileCandidate, error) {
	if environment == nil {
		return ProfileCandidate{}, fmt.Errorf("%w: provider preparation environment was not captured", task.ErrEvidenceFault)
	}
	if err := c.ValidateRequest(request); err != nil {
		return ProfileCandidate{}, err
	}
	registration, err := c.Lookup(request.Provider)
	if err != nil {
		return ProfileCandidate{}, err
	}
	candidate, err := prepare(registration, slices.Clone(environment))
	if err != nil {
		return ProfileCandidate{}, fmt.Errorf("%w: %w", ErrProfileUnavailable, err)
	}
	if candidate.Directory != request.CanonicalCwd {
		return ProfileCandidate{}, task.ErrIdentityMismatch
	}
	if candidate.Finalize == nil {
		return ProfileCandidate{}, fmt.Errorf("%w: missing candidate finalizer", ErrProfileUnavailable)
	}
	if candidate.AcceptRefreshedNativeFacts != nil && (candidate.Inspection == nil || candidate.Inspection.Runtime == nil || candidate.Inspection.RuntimeOnly()) {
		return ProfileCandidate{}, fmt.Errorf("%w: a refreshed native facts decision requires a mixed native and runtime inspection", ErrProfileUnavailable)
	}
	candidate.WritableRoots = slices.Clone(candidate.WritableRoots)
	if candidate.Inspection != nil {
		definition, _, snapshotErr := candidate.Inspection.Snapshot()
		if snapshotErr != nil {
			return ProfileCandidate{}, snapshotErr
		}
		candidate.Inspection = &definition
	}
	bindCatalogFinalizer(request, &candidate, c.registry)
	if err = bindCatalogAdmission(request, &candidate, c.registry); err != nil {
		return ProfileCandidate{}, err
	}
	return candidate, nil
}

func bindCatalogFinalizer(request task.TaskRecord, candidate *ProfileCandidate, registry predicate.Registry) {
	source := *candidate
	candidate.Finalize = func(facts json.RawMessage, now time.Time) (PreparedProfile, error) {
		profile, finalizeErr := source.Finalize(facts, now)
		if finalizeErr != nil {
			return PreparedProfile{}, fmt.Errorf("%w: %w", ErrProfileUnavailable, finalizeErr)
		}
		if profile.Plan.Directory != source.Directory || !slices.Equal(profile.WritableRoots, source.WritableRoots) {
			return PreparedProfile{}, task.ErrIdentityMismatch
		}
		if _, resolveErr := registry.Resolve(profile.Plan.Predicate); resolveErr != nil {
			return PreparedProfile{}, fmt.Errorf("%w: provider returned an unregistered predicate: %w", ErrProfileUnavailable, resolveErr)
		}
		if runtimeErr := source.ValidateRuntimeProfile(profile); runtimeErr != nil {
			return PreparedProfile{}, runtimeErr
		}
		return finalizeCatalogProfile(request, profile)
	}
}

func bindCatalogAdmission(request task.TaskRecord, candidate *ProfileCandidate, registry predicate.Registry) error {
	if candidate.Admit == nil {
		return nil
	}
	if candidate.Inspection == nil || !candidate.Inspection.RuntimeOnly() {
		return fmt.Errorf("%w: static admission requires runtime-only inspection", ErrProfileUnavailable)
	}
	source := *candidate
	candidate.Admit = func() (PreparedProfile, error) {
		profile, admitErr := source.AdmissionProfile(request)
		if admitErr != nil {
			return PreparedProfile{}, fmt.Errorf("%w: %w", ErrProfileUnavailable, admitErr)
		}
		if _, resolveErr := registry.Resolve(profile.Plan.Predicate); resolveErr != nil {
			return PreparedProfile{}, fmt.Errorf("%w: provider returned an unregistered predicate: %w", ErrProfileUnavailable, resolveErr)
		}
		return normalizeCatalogProfile(request, profile, true)
	}
	return nil
}

// Prepare preserves the finite preparation path for providers without native
// inspection. It cannot bypass an inspection-dependent candidate's proof.
func (c Catalog) Prepare(request task.TaskRecord, environment []string) (PreparedProfile, error) {
	candidate, err := c.Candidate(request, environment)
	if err != nil {
		return PreparedProfile{}, err
	}
	if candidate.Inspection != nil {
		return PreparedProfile{}, fmt.Errorf("%w: native inspection is required", ErrProfileUnavailable)
	}
	return candidate.Finalize(nil, time.Now())
}

func finalizeCatalogProfile(request task.TaskRecord, profile PreparedProfile) (PreparedProfile, error) {
	return normalizeCatalogProfile(request, profile, false)
}

func normalizeCatalogProfile(request task.TaskRecord, profile PreparedProfile, admission bool) (PreparedProfile, error) {
	var err error
	profile.Plan.InputFiles, err = task.NormalizeInputFiles(profile.Plan.InputFiles)
	if err != nil {
		return PreparedProfile{}, fmt.Errorf("%w: invalid prepared input files: %w", ErrProfileUnavailable, err)
	}
	profile.Plan.OutputArtifacts, err = task.NormalizeOutputArtifacts(profile.Plan.OutputArtifacts)
	if err != nil {
		return PreparedProfile{}, fmt.Errorf("%w: invalid prepared output artifacts: %w", ErrProfileUnavailable, err)
	}
	if err = task.ValidateInputOutputBindings(profile.Plan.InputFiles, profile.Plan.OutputArtifacts); err != nil {
		return PreparedProfile{}, fmt.Errorf("%w: invalid prepared artifact bindings: %w", ErrProfileUnavailable, err)
	}
	if err = task.ValidateOutputArtifacts(profile.Plan.OutputArtifacts, profile.Plan.OutputWriterContract); err != nil {
		return PreparedProfile{}, fmt.Errorf("%w: invalid prepared output contract: %w", ErrProfileUnavailable, err)
	}
	validate := profile.Validate
	if admission {
		validate = profile.ValidateAdmission
	}
	if err = validate(request); err != nil {
		return PreparedProfile{}, fmt.Errorf("%w: invalid finalized profile: %w", ErrProfileUnavailable, err)
	}
	return cloneCandidateProfile(profile), nil
}

func validateInteractionCapability(description Description) error {
	capability := description.Interaction
	declared := slices.Contains(description.SupportedOptions, OptionInteractive)
	if declared != (capability.Clarification || capability.Steering) {
		return fmt.Errorf("%w: inconsistent interaction options", ErrInvalidDescriptor)
	}
	if declared && len(capability.SupportedModes) == 0 {
		return fmt.Errorf("%w: missing interaction permission modes", ErrInvalidDescriptor)
	}
	for _, mode := range capability.SupportedModes {
		if !declared || !slices.Contains(description.SupportedModes, mode) {
			return fmt.Errorf("%w: invalid interaction permission mode", ErrInvalidDescriptor)
		}
	}
	return nil
}
